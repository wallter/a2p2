package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/remote"
)

// remoteTest is a stand-in for the permissions of one daemon.
type remoteTest struct {
	link    atomic.Pointer[remote.Link]
	mu      sync.Mutex
	allowed []string
	changed chan struct{}
}

func withRemote(m *machine) *remoteTest {
	r := &remoteTest{changed: make(chan struct{}, 1)}
	side := newRemoteSide()
	side.changed = r.changed
	side.link = func(l remote.Link) { r.link.Store(&l) }
	side.granted = func() []string {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.allowed
	}
	side.serve = func(_ context.Context, from string, q remote.Request) remote.Reply {
		if q.Op == "big" {
			return remote.Reply{Result: json.RawMessage(`"` + strings.Repeat("x", remote.MaxReply-100) + `"`)}
		}
		b, _ := json.Marshal(from)
		return remote.Reply{Result: b}
	}
	m.stop()
	m.remote = &side
	m.start()
	return r
}

func (r *remoteTest) allow(computers ...string) {
	r.mu.Lock()
	r.allowed = computers
	r.mu.Unlock()
	r.changed <- struct{}{}
}

func (r *remoteTest) call(computer, op string) (remote.Reply, error) {
	return (*r.link.Load()).Call(context.Background(), computer, remote.Request{Op: op})
}

func TestTwoDaemonsControlEachOtherAlthoughOneOnlyDialsOut(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	a, b := newMachine(t, "alpha"), newOutbound(t, "beta")
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	ann := a.agent("ann")
	join(t, a, b, room, localapi.InviteReq{}, false)
	bea := b.agent("bea")
	ra, rb := withRemote(a), withRemote(b)

	answered := func(from *remoteTest, self, to string) func() bool {
		return func() bool {
			r, err := from.call(to, "who")
			if err != nil && !errors.Is(err, remote.ErrUnreachable) {
				t.Fatalf("call: %v", err)
			}
			return err == nil && string(r.Result) == `"`+self+`"`
		}
	}
	// To the one that listens, by dialling it.
	within(t, 10*time.Second, "an answer of the listening computer", answered(rb, b.node, a.node))
	// To the one that only dials out, once it allows it.
	if _, err := ra.call(b.node, "who"); !errors.Is(err, remote.ErrUnreachable) {
		t.Fatalf("without a permission: %v", err)
	}
	rb.allow(a.node)
	within(t, 10*time.Second, "an answer over the link", answered(ra, a.node, b.node))

	// Messages pass while the link is busy.
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for ctx.Err() == nil {
				if _, err := ra.call(b.node, "big"); err != nil {
					time.Sleep(50 * time.Millisecond)
				}
			}
		})
	}
	for _, s := range []struct {
		from, to *machine
		as, in   string
	}{{a, b, ann, bea}, {b, a, bea, ann}} {
		msg := call[localapi.SendResp](s.from, "send", localapi.SendReq{Agent: s.as, Room: room, Text: "meanwhile"}).Message
		within(t, 10*time.Second, "a message during remote control", func() bool {
			h := call[localapi.Entries](s.to, "history", localapi.HistoryReq{Room: room, Agent: s.in})
			for _, e := range h.Entries {
				if e.ID == msg {
					return true
				}
			}
			return false
		})
	}
	cancel()
	wg.Wait()

	a.stop()
	a.start()
	within(t, 20*time.Second, "an answer after a restart of the caller", answered(ra, a.node, b.node))
	b.stop()
	b.start()
	within(t, 20*time.Second, "an answer after a restart of the controlled computer", answered(ra, a.node, b.node))
	rb.allow()
	within(t, 10*time.Second, "the end of the link", func() bool {
		_, err := ra.call(b.node, "who")
		return errors.Is(err, remote.ErrUnreachable)
	})
	b.setNet(node.NetworkOff)
	if _, err := rb.call(a.node, "who"); !errors.Is(err, remote.ErrUnreachable) {
		t.Fatalf("with networking off: %v", err)
	}
}
