package node

import (
	"context"
	"slices"
	"testing"
)

// An invite's addresses are a new list: without repeats, at most MaxAddrs
// (review of D88, which removed the copy the mapped address used to make).
func TestAnInviteCopiesAndDeduplicatesTheAdvertisedAddresses(t *testing.T) {
	e := newSurf(t)
	e.net = Network{State: NetworkOn, Listen: "127.0.0.1:7423"}
	lan := "192.168.1.5:7423"
	adv := []string{lan, lan, lan, lan, lan, lan, lan, "203.0.113.9:7423"}
	e.addrs = slices.Clone(adv)
	e.open()
	ctx := context.Background()
	if _, err := e.s.CreateRoom(ctx, "team"); err != nil {
		t.Fatal(err)
	}
	inv, err := e.s.Invite(ctx, "team", "member", false)
	if err != nil {
		t.Fatal(err)
	}
	got := mustToken(t, inv.Token)
	if !slices.Equal(got.Addrs, []string{lan, "203.0.113.9:7423"}) {
		t.Fatalf("invite addrs %v", got.Addrs)
	}
	if !slices.Equal(e.s.Addrs(), adv) {
		t.Fatalf("the advertised list changed: %v", e.s.Addrs())
	}
}
