package node

import (
	"context"
	"errors"
	"slices"
	"strings"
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

func TestAJoinIsPolledAtItsTimeAndAtOnceAfterTheClockIsSetBack(t *testing.T) {
	t.Parallel()
	start := lclock().Add(0)
	pg := &paging{}
	pg.tried(start, false)
	last := start.Add(time.Hour)
	pg.tried(last, false)
	for _, c := range []struct {
		after time.Duration
		want  bool
	}{{0, false}, {JoinRetryMax - JoinRetry, false}, {JoinRetryMax - time.Millisecond, false}, {JoinRetryMax, true}} {
		if got := pg.due(last.Add(c.after)); got != c.want {
			t.Errorf("%s after a poll: due %v, want %v", c.after, got, c.want)
		}
	}
	for _, back := range []time.Duration{time.Second, 30 * time.Second, 2 * time.Hour} {
		pg = &paging{silent: start}
		pg.tried(last, false)
		if at := last.Add(40 * time.Second); pg.due(at) || !pg.due(at.Add(-back)) {
			t.Errorf("clock set back by %s: not polled at once", back)
		}
	}
}

func TestLeavingARoomNotYetJoinedCancelsTheJoin(t *testing.T) {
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
		if err := s.Leave(ctx, "other"); err == nil || !strings.Contains(err.Error(), "no room") {
			t.Fatalf("leaving a room neither held nor being joined: %v", err)
		}
		if err := s.Leave(ctx, name); err != nil {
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
		if err := s.Leave(ctx, name); err == nil {
			t.Fatal("cancelled twice")
		}

		tok := a.invite(room, RoleMember, false)
		b.preview(j, tok)
		if o := b.accept(j, tok, 0); o.State != JoinStateAccepted {
			t.Fatalf("a new invite after cancelling: %+v", o)
		}
		a.confirm(a.onlyRequest(room).ID)
		wantOutcome(t, b.resume(j, 0), JoinStateSigned, "")
	}
}

func TestLeavingARoomWhoseJoinCompletesMeanwhileLeavesIt(t *testing.T) {
	t.Parallel()
	a, b, _, j, _ := pendingJoin(t)
	ctx := context.Background()
	s := &Surface{m: b.m, r: b.r, j: j, local: localRoomID(b.id), net: Network{State: NetworkOn}}
	js, _ := b.st.Joins(ctx, store.JoinAccepted)
	a.confirm(a.onlyRequest(js[0].Room).ID)
	b.m.testHook = func(p string) error {
		if p == "leave:joins" {
			wantOutcome(t, b.resume(j, 0), JoinStateSigned, "")
		}
		return nil
	}
	if err := s.Leave(ctx, "team"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.r.State(js[0].Room); !errors.Is(err, ErrNoRoom) {
		t.Fatalf("the room joined meanwhile is still held: %v", err)
	}
}

func TestCancellingAJoinWhilePagesArriveKeepsNothingOfTheRoom(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"join:pin", "join:receive"} {
		a, b, _, j, _ := pendingJoin(t)
		ctx := context.Background()
		s := &Surface{m: b.m, r: b.r, j: j, local: localRoomID(b.id), net: Network{State: NetworkOn}}
		js, _ := b.st.Joins(ctx, store.JoinAccepted)
		a.confirm(a.onlyRequest(js[0].Room).ID)
		left := make(chan error, 1)
		hit := false
		b.m.testHook = func(p string) error {
			if p != point || hit {
				return nil
			}
			hit = true
			if point == "join:receive" {
				go func() { left <- s.Leave(ctx, "team") }()
				return nil
			}
			left <- s.Leave(ctx, "team")
			return nil
		}
		_, _ = j.Resume(ctx, 0)
		if err := <-left; err != nil {
			t.Fatalf("%s: %v", point, err)
		}
		if _, err := b.r.State(js[0].Room); !errors.Is(err, ErrNoRoom) {
			t.Fatalf("%s: the room is still held: %v", point, err)
		}
	}
}
