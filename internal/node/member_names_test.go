package node

import (
	"testing"
	"time"
)

// The log of a room does not name the machine that made it. Who joined by its
// invite knows its name from there, wherever members are named, also after a
// restart.
func TestTheMakerOfARoomHasItsNameWhereverMembersAreNamed(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b := newLNode(t, "alpha", clock), newLNode(t, "beta", clock)
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	tok := a.invite(room, RoleMember, false)
	j := b.joiner(jn)
	b.preview(j, tok)
	b.accept(j, tok, 0)
	a.confirm(a.onlyRequest(room).ID)
	b.resume(j, time.Minute)

	restarted, err := OpenRooms(t.Context(), b.r.m)
	if err != nil {
		t.Fatal(err)
	}
	for when, r := range map[string]*Rooms{"joined": b.r, "after a restart": restarted} {
		if got := r.nameOf(a.id); got != "alpha" {
			t.Errorf("%s: nameOf gives %q", when, got)
		}
		if got := membersNamed([]string{a.id, b.id}, r.memberNames(room), "Alpha"); len(got) != 1 || got[0] != a.id {
			t.Errorf("%s: a command that names alpha finds %v", when, got)
		}
		if got, want := r.machineCalled(room, a.id), "alpha ("+short(a.id)+")"; got != want {
			t.Errorf("%s: a sentence calls it %q", when, got)
		}
		if got := r.nameOf(b.id); got != "beta" {
			t.Errorf("%s: nameOf gives %q for the member", when, got)
		}
	}
}
