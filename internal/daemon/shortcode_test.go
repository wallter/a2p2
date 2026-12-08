package daemon

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

const someNode = "423e3a57784c93b7ff17b054da29741a5c0ffee15ba5eba11c0deca7f00dbabe"

// config.json's introducer is "<node id>@host:port"; anything else is
// refused with a message that names the key and holds no value of it.
//
// Requirements: T3; D83
func TestTheIntroducerIsANodeIDAtHostPortAndABadOneIsRefused(t *testing.T) {
	for _, ok := range []struct{ in, node, addr string }{
		{someNode + "@hub.example.net:7423", someNode, "hub.example.net:7423"},
		{someNode + "@203.0.113.7:9000", someNode, "203.0.113.7:9000"},
		{someNode + "@[2001:db8::7]:7423", someNode, "[2001:db8::7]:7423"},
	} {
		n, a, err := ParseIntroducer(ok.in)
		if err != nil || n != ok.node || a != ok.addr {
			t.Errorf("%q: %q %q %v", ok.in, n, a, err)
		}
	}
	for _, bad := range []string{
		"", "hub.example.net:7423", someNode, someNode + "@", someNode + "@hub.example.net",
		someNode + "@hub.example.net:0", someNode + "@hub.example.net:70000", someNode + "@:7423",
		someNode[:8] + "@hub.example.net:7423", someNode + "@bad host:7423", someNode + "@hub.example.net:07423", "SECRETVALUE@hub.example.net:7423",
	} {
		_, _, err := ParseIntroducer(bad)
		if err == nil {
			t.Errorf("%q accepted", bad)
			continue
		}
		if !strings.Contains(err.Error(), `"introducer"`) || strings.Contains(err.Error(), "SECRETVALUE") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// A daemon whose config.json has a bad introducer does not start, and
// says why.
//
// Requirements: T3; D83
func TestADaemonWithABadIntroducerRefusesToStart(t *testing.T) {
	home, err := os.MkdirTemp(sockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	if err := SaveConfig(home, Config{Name: "x", UI: "127.0.0.1:0", Introducer: "hub.example.net:7423"}); err != nil {
		t.Fatal(err)
	}
	err = RunWith(context.Background(), home, "test", RunOpts{Ready: func() { t.Error("started") }})
	if err == nil || !strings.Contains(err.Error(), `fix "introducer" in config.json`) {
		t.Fatalf("got %v", err)
	}
}

// Two real daemons on loopback: the admin issues a short code; the
// joiner, whose config.json names the admin as its introducer, resolves
// it, previews, accepts, and the admin's person approves a request that
// names the code; the joiner is then a member. The code is used up: a
// second resolve is no_code, and a cancelled code is dead at once.
//
// Requirements: T3, P3; D83
func TestTwoDaemonsJoinWithAShortCodeThroughTheIntroducer(t *testing.T) {
	if testing.Short() {
		t.Skip("starts daemons")
	}
	a := newMachine(t, "alpha")
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "team"}).ID
	intro := a.node + "@" + a.ln.ln.Addr().String()
	b := newMachineWith(t, "beta", func(home string) {
		if err := SaveConfig(home, Config{Name: "beta", UI: "127.0.0.1:0", Introducer: intro}); err != nil {
			t.Fatal(err)
		}
	})
	b.setNet(node.NetworkOn)

	inv := call[localapi.InviteShortResp](a, "room/invite/short", localapi.InviteReq{Room: "team", Role: node.RoleMember})
	if len(inv.Code) != 7 || inv.Code[3] != '-' || inv.Room != room {
		t.Fatalf("short invite = %+v", inv)
	}
	tok := call[localapi.ResolveShortResp](b, "room/join/short", localapi.ResolveShortReq{Code: strings.ToLower(inv.Code)})
	pv := call[localapi.PreviewResp](b, "room/join", localapi.JoinReq{Token: tok.Token})
	if pv.Room.ID != room || pv.Admin != a.node || pv.Role != node.RoleMember || pv.AdminName != "alpha" {
		t.Fatalf("preview = %+v", pv)
	}
	acc := call[localapi.AcceptResp](b, "room/join/accept", localapi.AcceptReq{Token: tok.Token, Preview: pv.Preview})
	if acc.State != node.JoinStateAccepted {
		t.Fatalf("accept = %+v", acc)
	}
	qs := call[localapi.RequestsResp](a, "requests", localapi.Empty{})
	i := slices.IndexFunc(qs.Requests, func(q localapi.Request) bool { return q.Node == b.node })
	if i < 0 || qs.Requests[i].ShortCode != inv.Code {
		t.Fatalf("requests = %+v", qs)
	}
	cf := call[localapi.ConfirmResp](a, "confirm", localapi.ConfirmReq{ID: qs.Requests[i].ID, Text: qs.Requests[i].Text, Approve: true})
	if cf.State != store.RequestApproved {
		t.Fatalf("confirm = %+v", cf)
	}
	eventually(t, "the joiner to hold the room", func() bool {
		var rl localapi.RoomsResp
		err := b.c.Call(context.Background(), "room/list", localapi.RoomListReq{Room: room}, &rl)
		return err == nil && len(rl.Rooms) == 1 && slices.ContainsFunc(rl.Rooms[0].Members, func(m localapi.Member) bool { return m.Node == b.node })
	})

	// Used up: a third machine that pins the admin gets no_code.
	c := newMachineWith(t, "gamma", func(home string) {
		if err := SaveConfig(home, Config{Name: "gamma", UI: "127.0.0.1:0", Introducer: intro}); err != nil {
			t.Fatal(err)
		}
	})
	c.setNet(node.NetworkOn)
	var ue *localapi.Error
	err := c.c.Call(context.Background(), "room/join/short", localapi.ResolveShortReq{Code: inv.Code}, &localapi.ResolveShortResp{})
	if !errors.As(err, &ue) || ue.Code != node.ErrorShortNoCode {
		t.Fatalf("a used code: %v", err)
	}
	// Cancelled: dead at once.
	inv2 := call[localapi.InviteShortResp](a, "room/invite/short", localapi.InviteReq{Room: "team"})
	call[localapi.Empty](a, "room/invite/cancel", localapi.CodeReq{Code: inv2.Code})
	err = c.c.Call(context.Background(), "room/join/short", localapi.ResolveShortReq{Code: inv2.Code}, &localapi.ResolveShortResp{})
	if !errors.As(err, &ue) || ue.Code != node.ErrorShortNoCode {
		t.Fatalf("a cancelled code: %v", err)
	}
	if _, err := core.ParseShortCode(inv2.Code); err != nil {
		t.Fatalf("the code shown does not parse: %v", err)
	}
}
