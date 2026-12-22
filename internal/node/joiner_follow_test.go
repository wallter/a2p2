package node

import (
	"context"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

type countedJoins struct {
	JoinTransport
	dials int
}

func (c *countedJoins) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (JoinReply, error) {
	c.dials++
	return c.JoinTransport.Join(ctx, addrs, check, body)
}

func pendingJoin(t *testing.T) (a, b *lnode, jn *joinNet, j *Joiner, link *countedJoins) {
	t.Helper()
	clock := lclock()
	a, b, jn = newLNode(t, "a", clock), newLNode(t, "b", clock), newJoinNet()
	jn.serve(a)
	j = b.joiner(jn)
	link = &countedJoins{JoinTransport: j.t}
	j.t = link
	room := a.create("team")
	token := a.invite(room, RoleMember, false)
	b.preview(j, token)
	if o := b.accept(j, token, 0); o.State != JoinStateAccepted {
		t.Fatalf("accept: %+v", o)
	}
	link.dials = 0
	return a, b, jn, j, link
}

func TestAJoinWhoseAdminIsAwayIsPolledOftenAtFirstAndThenOnceAMinute(t *testing.T) {
	t.Parallel()
	for name, wrongKey := range map[string]bool{"unreachable": false, "another machine at its address": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, b, jn, j, link := pendingJoin(t)
			imp := newLNode(t, "imp", b.clock)
			away := func(is bool) {
				switch {
				case !wrongKey:
					jn.down[addrOf(a)] = is
				case is:
					jn.serveAt(addrOf(a), imp)
				default:
					jn.serve(a)
				}
			}
			poll := func(d time.Duration) int {
				before := link.dials
				for range int(d / JoinRetry) {
					*b.clock = b.clock.Add(JoinRetry)
					_, _ = j.Resume(context.Background(), 0)
				}
				return link.dials - before
			}
			if n := poll(time.Minute); n != 12 {
				t.Fatalf("while the admin answers: %d polls a minute, want 12", n)
			}
			away(true)
			if n := poll(time.Minute); n < 10 {
				t.Errorf("%d polls in the first minute away, want one about every 5 s", n)
			}
			poll(4 * time.Minute)
			away(false)
			poll(JoinRetryMax)
			if n := poll(time.Minute); n != 12 {
				t.Errorf("%d polls a minute once the admin is back, want 12", n)
			}

			away(true)
			poll(10 * time.Minute)
			if n := poll(time.Hour); n < 55 || n > 70 {
				t.Errorf("%d polls in a later hour, want about 60", n)
			}
			away(false)
			poll(JoinRetryMax)
			if js, err := b.st.Joins(context.Background(), ""); err != nil || len(js) != 1 || js[0].State != store.JoinExpired {
				t.Errorf("a minute after the admin is back: %+v %v, want the expired invite's join ended", js, err)
			}
		})
	}
}

func TestAClockSetBackDoesNotStopThePollsOfAJoin(t *testing.T) {
	t.Parallel()
	a, b, jn, j, link := pendingJoin(t)
	jn.down[addrOf(a)] = true
	*b.clock = b.clock.Add(time.Hour)
	_, _ = j.Resume(context.Background(), 0)
	*b.clock = b.clock.Add(-time.Hour)
	before := link.dials
	_, _ = j.Resume(context.Background(), 0)
	if link.dials != before+1 {
		t.Fatal("the join was not polled after the clock was set back")
	}
}
