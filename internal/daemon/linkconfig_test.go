package daemon

import (
	"slices"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// config.json link_advertise and link_peers are read as written, and
// written back unchanged.
//
// Requirements: N2
func TestConfigReadsLinkAdvertiseAndLinkPeers(t *testing.T) {
	home := t.TempDir()
	want := Config{Name: "x", LinkAdvertise: "https://hub.example/a2p2",
		LinkPeers: map[string]string{"c0ffee": "https://peer.example"}}
	if err := SaveConfig(home, want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(home)
	if err != nil || got.LinkAdvertise != want.LinkAdvertise || got.LinkPeers["c0ffee"] != "https://peer.example" {
		t.Fatalf("%+v %v", got, err)
	}
	if empty, _ := LoadConfig(t.TempDir()); empty.LinkAdvertise != "" || empty.LinkPeers != nil {
		t.Fatalf("absent keys: %+v", empty)
	}
}

// A machine with networking on puts its link_advertise URL in the invites
// it makes, beside its host:port addresses; a URL that is not a link URL
// is left out, shown with why, and the invite is still made.
//
// Requirements: T3; N2
func TestLinkAdvertiseGoesIntoInvitesWhileNetworkingIsOnAndABadOneIsLeftOut(t *testing.T) {
	for _, c := range []struct {
		adv   string
		links []string
	}{
		{"https://hub.example:8443/a2p2", []string{"https://hub.example:8443/a2p2"}},
		{"http://hub.example:8080", nil},
		{"https://user@hub.example", nil},
	} {
		m := newMachineWith(t, "a", func(home string) {
			if err := SaveConfig(home, Config{Name: "a", UI: "127.0.0.1:0", LinkAdvertise: c.adv}); err != nil {
				t.Fatal(err)
			}
		})
		m.decide(localapi.NetReq{State: node.NetworkOn, Listen: m.ln.ln.Addr().String()})
		call[localapi.Room](m, "room/create", localapi.RoomReq{Room: "team"})
		inv := call[localapi.InviteResp](m, "room/invite", localapi.InviteReq{Room: "team"})
		tok, err := core.DecodeToken(inv.Token)
		if err != nil || !slices.Equal(tok.Links, c.links) || len(tok.Addrs) == 0 {
			t.Fatalf("%q: token %+v %v", c.adv, tok, err)
		}
		st := call[localapi.Status](m, "status", localapi.Empty{})
		for _, a := range st.Listen {
			if core.IsLinkURL(a) {
				t.Fatalf("%q: the link URL is among the host:port addresses: %v", c.adv, st.Listen)
			}
		}
		m.stop()
	}
}
