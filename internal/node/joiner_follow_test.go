package node

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type countedJoins struct {
	wire.JoinTransport
	dials int
}

func (c *countedJoins) Join(ctx context.Context, addrs []string, check func(string) error, body []byte) (wire.JoinReply, error) {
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
	if o := b.accept(j, token, 0); o.State != wire.JoinStateAccepted {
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

func TestAWaitingJoinKeepsAskingWhileAPersonDecides(t *testing.T) {
	t.Parallel()
	a, _, jn, j, link := pendingJoin(t)
	polls := func() int {
		link.dials = 0
		if _, err := j.Resume(context.Background(), 5*time.Minute); err != nil {
			t.Fatal(err)
		}
		return link.dials
	}
	if n := polls(); n < 55 {
		t.Errorf("%d polls in 5 minutes, want one every 5 s: the approval is noticed late", n)
	}
	jn.down[addrOf(a)] = true
	if n := polls(); n > 12 {
		t.Errorf("%d polls in 5 minutes of a machine that does not answer, want them further and further apart", n)
	}
}

func TestAJoinIsPolledOftenAgainInTheSameWaitOnceItsAdminIsBack(t *testing.T) {
	t.Parallel()
	a, _, jn, j, _ := pendingJoin(t)
	jn.down[addrOf(a)] = true
	var pauses []time.Duration
	sleep := j.o.Sleep
	j.o.Sleep = func(ctx context.Context, d time.Duration) error {
		if pauses = append(pauses, d); len(pauses) == 4 {
			jn.down[addrOf(a)] = false
		}
		return sleep(ctx, d)
	}
	if _, err := j.Resume(context.Background(), 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	if len(pauses) < 6 || pauses[3] <= JoinRetry || pauses[4] != JoinRetry || pauses[5] != JoinRetry {
		t.Errorf("pauses %v, want them longer while nobody answers and %v from the first answer on", pauses[:min(len(pauses), 8)], JoinRetry)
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

func TestAPendingJoinCanBeCancelledByLabelOrID(t *testing.T) {
	t.Parallel()
	for _, byID := range []bool{false, true} {
		a, b, _, j, link := pendingJoin(t)
		ctx := context.Background()
		s := &Surface{m: b.m, r: b.r, j: j, local: localRoomID(b.id), net: Network{State: NetworkOn}}
		js, err := b.st.Joins(ctx, store.JoinAccepted)
		if err != nil || len(js) != 1 {
			t.Fatalf("pending joins %+v %v", js, err)
		}
		room, name := js[0].Room, "team"
		if byID {
			name = room
		}
		if err := s.CancelJoin(ctx, "other"); err == nil || !strings.Contains(err.Error(), "no room") {
			t.Fatalf("cancelling a room neither held nor being joined: %v", err)
		}
		if err := s.Leave(ctx, name); err == nil || !strings.Contains(err.Error(), "no room") {
			t.Fatalf("leaving a room not held: %v", err)
		}
		if err := s.CancelJoin(ctx, name); err != nil {
			t.Fatal(err)
		}
		a.confirm(a.onlyRequest(room).ID)
		*b.clock = b.clock.Add(time.Minute)
		if got := b.resume(j, 0); len(got) != 0 || link.dials != 0 {
			t.Fatalf("after cancelling: %+v, %d dials", got, link.dials)
		}
		if rooms, err := b.st.LogRooms(ctx); err != nil || slices.ContainsFunc(rooms, func(r store.LogRoom) bool { return r.ID == room }) {
			t.Fatalf("the cancelled room is held: %+v %v", rooms, err)
		}
		if err := s.CancelJoin(ctx, name); err == nil {
			t.Fatal("cancelled twice")
		}

		tok := a.invite(room, RoleMember, false)
		b.preview(j, tok)
		if o := b.accept(j, tok, 0); o.State != wire.JoinStateAccepted {
			t.Fatalf("a new invite after cancelling: %+v", o)
		}
		a.confirm(a.onlyRequest(room).ID)
		wantOutcome(t, b.resume(j, 0), wire.JoinStateSigned, "")
	}
}

func TestCancellingAJoinThatCompletedKeepsTheRoomAndItsMessages(t *testing.T) {
	t.Parallel()
	a, b, _, j, _ := pendingJoin(t)
	ctx := context.Background()
	s := &Surface{m: b.m, r: b.r, j: j, local: localRoomID(b.id), net: Network{State: NetworkOn}}
	js, _ := b.st.Joins(ctx, store.JoinAccepted)
	room := js[0].Room
	a.confirm(a.onlyRequest(room).ID)
	wantOutcome(t, b.resume(j, 0), wire.JoinStateSigned, "")
	b.register("bob")
	b.send(room, "bob", "keep me")
	for _, name := range []string{"team", room} {
		if err := s.CancelJoin(ctx, name); err == nil || !strings.Contains(err.Error(), "a2p2 room leave "+name) {
			t.Fatalf("cancelling a completed join: %v", err)
		}
	}
	if got := b.records(room); len(got) != 1 || !slices.Contains(b.state(room).Members, b.id) {
		t.Fatalf("%d messages left, members %v", len(got), b.state(room).Members)
	}
}

func TestCancellingAJoinWhilePagesArriveEndsItOrLeavesTheRoomHeld(t *testing.T) {
	t.Parallel()
	for point, held := range map[string]bool{"join:pin": false, "join:receive": true} {
		a, b, _, j, _ := pendingJoin(t)
		ctx := context.Background()
		s := &Surface{m: b.m, r: b.r, j: j, local: localRoomID(b.id), net: Network{State: NetworkOn}}
		js, _ := b.st.Joins(ctx, store.JoinAccepted)
		a.confirm(a.onlyRequest(js[0].Room).ID)
		hit := false
		var cerr error
		b.m.testHook = func(p string) error {
			if p == point && !hit {
				hit, cerr = true, s.CancelJoin(ctx, "team")
			}
			return nil
		}
		_, _ = j.Resume(ctx, 0)
		_, err := b.r.State(js[0].Room)
		if !hit || (cerr != nil) != held || (err == nil) != held {
			t.Fatalf("%s: reached %v, cancel %v, room %v; want held %v", point, hit, cerr, err, held)
		}
	}
}
