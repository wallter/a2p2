package node

import (
	"bytes"
	"context"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

// KeyOf is historical: a member removed from the room keeps its key here,
// so a request it signs can still be verified; IsCurrentMember drops it at
// once, so the link server classes it as a stranger. A node no log names
// has neither, this machine is never a current member of its own rooms,
// and leaving a room drops the keys only it carried.
//
// Requirements: T1; PROTOCOL 11.5
func TestKeyOfKeepsAFormerMembersKeyButIsCurrentMemberDropsIt(t *testing.T) {
	a, b, _, room := pairWithHistory(t)
	if k := a.r.KeyOf(b.id); k == nil || k.NodeID() != b.id || !a.r.IsCurrentMember(b.id) {
		t.Fatalf("member: key %v, current %v", k, a.r.IsCurrentMember(b.id))
	}
	if k := a.r.KeyOf(a.id); k == nil || !bytes.Equal(k.Bytes(), a.r.m.key.Public().Bytes()) || a.r.IsCurrentMember(a.id) {
		t.Fatal("own key, or self a current member")
	}
	if a.r.KeyOf(junkNode(1)) != nil || a.r.IsCurrentMember(junkNode(1)) {
		t.Fatal("a node no log names")
	}
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	if a.r.IsCurrentMember(b.id) {
		t.Fatal("a removed member is still current")
	}
	if k := a.r.KeyOf(b.id); k == nil || k.NodeID() != b.id {
		t.Fatal("a removed member's key is gone from the logs' keys")
	}
	if b.r.KeyOf(a.id) == nil {
		t.Fatal("the member does not hold the admin's key")
	}
	if err := b.r.Leave(context.Background(), room); err != nil {
		t.Fatal(err)
	}
	if b.r.KeyOf(a.id) != nil || b.r.IsCurrentMember(a.id) {
		t.Fatal("a left room's keys are still held")
	}
}
