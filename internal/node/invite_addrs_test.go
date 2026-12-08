package node

import (
	"context"
	"slices"
	"testing"
)

// An invite's addresses are a new list: without repeats, at most MaxAddrs
// with the link URLs kept, and creating it never writes into the list the
// run advertises (review of D88, which removed the copy the mapped
// address used to make).
func TestAnInviteCopiesAndDeduplicatesTheAdvertisedAddresses(t *testing.T) {
	e := newSurf(t)
	e.net = Network{State: NetworkOn, Listen: "127.0.0.1:7423"}
	lan := "192.168.1.5:7423"
	adv := []string{lan, lan, lan, lan, lan, lan, lan, "203.0.113.9:7423"}
	e.addrs = slices.Clone(adv)
	e.open()
	e.s.links = []string{"https://a2p2.example/x"}
	ctx := context.Background()
	if _, err := e.s.CreateRoom(ctx, "team"); err != nil {
		t.Fatal(err)
	}
	inv, err := e.s.Invite(ctx, "team", "member", false)
	if err != nil {
		t.Fatal(err)
	}
	got := mustToken(t, inv.Token)
	if !slices.Equal(got.Addrs, []string{lan, "203.0.113.9:7423"}) || !slices.Equal(got.Links, e.s.links) {
		t.Fatalf("invite addrs %v links %v", got.Addrs, got.Links)
	}
	if !slices.Equal(e.s.Addrs(), adv) {
		t.Fatalf("the advertised list changed: %v", e.s.Addrs())
	}
}
