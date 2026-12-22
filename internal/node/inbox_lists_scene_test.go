package node

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// listScene is a room of two machines in which the file lists of a's messages
// reach b only when the test lets them.
type listScene struct {
	t     *testing.T
	a, b  *fnode
	s     *Surface
	room  string
	agent string
	gate  chan struct{} // closed to let b commit the lists it fetched
}

// listGone makes a serve no list, as an author that went offline.
const listGone = true

func inListScene(t *testing.T, gone bool, run func(*listScene)) {
	t.Helper()
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ns := filesNet(t, "a", "b")
		e := &listScene{t: t, a: ns[0], b: ns[1], gate: make(chan struct{})}
		e.room = fileRoom(t, e.a, e.b)
		var err error
		if e.s, err = OpenSurface(context.Background(), e.b.m, e.b.r, SurfaceOpts{Name: "b"}); err != nil {
			t.Fatal(err)
		}
		ag, err := e.s.Register(context.Background(), "claude", "lead", "")
		if err != nil {
			t.Fatal(err)
		}
		e.agent = ag.ID
		e.level(store.LevelAll)
		e.b.m.testHook = func(point string) error {
			if point == "files:commit" {
				<-e.gate
			}
			return nil
		}
		if gone {
			fn := e.a.fn
			fn.mu.Lock()
			delete(fn.nodes, e.a.id)
			fn.mu.Unlock()
		}
		ctx, stop := context.WithCancel(context.Background())
		ran := make(chan struct{})
		go func() {
			defer close(ran)
			e.b.f.Run(ctx, time.Hour)
		}()
		defer func() {
			e.open()
			stop()
			<-ran
			e.b.f.Close()
			e.a.f.Close()
		}()
		run(e)
	})
}

func (e *listScene) level(level string) {
	e.t.Helper()
	if _, err := e.s.Levels(context.Background(), e.agent, "", level); err != nil {
		e.t.Fatal(err)
	}
}

func (e *listScene) open() {
	select {
	case <-e.gate:
	default:
		close(e.gate)
	}
}

func (e *listScene) pull() {
	e.t.Helper()
	e.b.mustPull(e.room, e.a.pnode, PullOpts{Offer: true})
}

// idle waits until b's daemon is idle: its goroutines read the clock that a
// send moves.
func (e *listScene) idle() { synctest.Wait() }

// file sends a message with a file and brings its text to b.
func (e *listScene) file(text string) string {
	e.t.Helper()
	e.idle()
	id, _ := e.a.sendFiles(e.room, "alice", text, writeSource(e.t, "note.txt", "bytes of "+text))
	e.pull()
	return id
}

func (e *listScene) text(text string) string {
	e.t.Helper()
	e.idle()
	id := e.a.send(e.room, "alice", text)
	e.pull()
	return id
}

type listRead struct {
	v    InboxView
	err  error
	took time.Duration
}

func (e *listScene) start(ctx context.Context, o InboxOpts) <-chan listRead {
	out := make(chan listRead, 1)
	began := time.Now()
	go func() {
		v, err := e.s.Inbox(ctx, e.agent, "", o)
		out <- listRead{v, err, time.Since(began)}
	}()
	synctest.Wait()
	return out
}

func (e *listScene) read(o InboxOpts) listRead {
	e.t.Helper()
	r := <-e.start(context.Background(), o)
	if r.err != nil {
		e.t.Fatal(r.err)
	}
	return r
}

func (e *listScene) receipts() map[string]string {
	e.t.Helper()
	var out map[string]string
	if err := e.b.st.View(context.Background(), func(rd *store.Reader) (err error) {
		out, err = rd.Receipts("lead", e.room)
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *listScene) wantHolding(ch <-chan listRead) {
	e.t.Helper()
	synctest.Wait()
	select {
	case r := <-ch:
		e.t.Fatalf("answered after %v without holding back: %+v %v", r.took, r.v, r.err)
	default:
	}
	if got := e.receipts(); len(got) != 0 {
		e.t.Fatalf("recorded as shown while holding back: %v", got)
	}
}

func wantTook(t *testing.T, r listRead, want time.Duration) {
	t.Helper()
	if r.err != nil || r.took != want {
		t.Fatalf("answered after %v (%v), want %v", r.took, r.err, want)
	}
}
