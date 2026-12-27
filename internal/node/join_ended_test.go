package node

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/wire"
)

// A script that starts again gives its invite again, perhaps at the moment when
// the daemon finishes the join.
func TestAnInviteGivenAgainWhileTheDaemonFinishesTheJoinIsJoined(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	j, tok := b.joiner(jn), a.invite(room, RoleMember, true)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	s := &Surface{m: b.m, r: b.r, j: j, net: Network{State: NetworkOutbound}}
	b.m.testHook = func(point string) error {
		if point == "join:preview" {
			b.resume(j, time.Minute)
		}
		return nil
	}
	if p, err := s.JoinPreview(t.Context(), tok); err != nil || p.State != wire.JoinStateSigned || p.Room != room {
		t.Fatalf("%+v %v", p, err)
	}
}

// The command that waits for the admin asks every minute. The daemon can finish
// the join between two of its calls.
func TestAWaitingJoinHearsTheEndThatTheDaemonSawFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	begin := func() (j *Joiner, tok, preview string) {
		j, tok = b.joiner(jn), a.invite(room, RoleMember, true)
		p := b.preview(j, tok)
		if o := b.accept(j, tok, 0); o.State != wire.JoinStateAccepted {
			t.Fatalf("accept: %+v", o)
		}
		return j, tok, p.ID
	}

	j, tok, preview := begin()
	if _, err := a.r.Confirm(ctx, a.onlyRequest(room).ID, false, ConfirmOpts{}); err != nil {
		t.Fatal(err)
	}
	told := b.resume(j, time.Minute)
	if o, err := j.JoinAccept(ctx, tok, preview, 0); err != nil || len(told) != 1 || o != told[0] || o.State != wire.JoinStateRefused {
		t.Fatalf("declined: the daemon saw %+v, the command %+v %v", told, o, err)
	}

	j, tok, preview = begin()
	a.confirm(a.onlyRequest(room).ID)
	told = b.resume(j, time.Minute)
	for _, j := range []*Joiner{j, b.joiner(jn)} { // also after a restart
		if o, err := j.JoinAccept(ctx, tok, preview, 0); err != nil || len(told) != 1 || o != told[0] || o.State != wire.JoinStateSigned {
			t.Fatalf("let in: the daemon saw %+v, the command %+v %v", told, o, err)
		}
	}
	if _, err := j.JoinAccept(ctx, tok, "another", 0); !errors.Is(err, ErrInviteUsed) {
		t.Fatalf("with other terms: %v", err)
	}
	if err := b.r.Leave(ctx, room); err != nil {
		t.Fatal(err)
	}
	if _, err := j.JoinAccept(ctx, tok, preview, 0); !errors.Is(err, ErrInviteUsed) {
		t.Fatalf("after the room was left: %v", err)
	}
}
