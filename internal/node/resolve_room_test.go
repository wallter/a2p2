package node

import "testing"

// A page that is open goes on naming the room by its id after the room was left.
func TestALabelNeverStandsForTheIDOfARoom(t *testing.T) {
	t.Parallel()
	_, _, a, _, room := allowPair(t)
	alike := a.create(room)
	if id, err := a.s.ResolveRoom(t.Context(), room); id != room || err != nil {
		t.Fatalf("%q %v", id, err)
	}
	if err := a.r.Leave(t.Context(), room); err != nil {
		t.Fatal(err)
	}
	if id, err := a.s.ResolveRoom(t.Context(), room); err == nil {
		t.Fatalf("the id of a room that was left names %q", id)
	}
	if id, err := a.s.ResolveRoom(t.Context(), alike); id != alike || err != nil {
		t.Fatalf("%q %v", id, err)
	}
}
