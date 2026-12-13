package daemon

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// allow gives a permission as a2p2 allow setup does: offered, shown, given.
// It also returns the offer's expiry, which the permission itself no
// longer carries.
func (m *machine) allow(req localapi.AllowReq) (localapi.Permission, string) {
	m.t.Helper()
	req.Listen = m.ln.ln.Addr().String()
	o := call[localapi.AllowOfferResp](m, "allow/offer", req)
	req.Expires, req.Text = o.Expires, o.Text
	return call[localapi.Permission](m, "allow/setup", req), o.Expires
}

// allowedNet turns networking on as an agent does, and waits for it.
func (m *machine) allowedNet(want string) {
	m.t.Helper()
	res := call[localapi.NetResp](m, "allow/net", localapi.AllowNetReq{By: "claude-" + m.node[:4]})
	if res.State != want {
		m.t.Fatalf("allow/net: %+v", res)
	}
	m.applied(want)
}

func (m *machine) applied(state string) {
	m.t.Helper()
	eventually(m.t, "networking to be "+state, func() bool {
		var st localapi.Status
		err := m.c.Call(context.Background(), "status", localapi.Empty{}, &st)
		return err == nil && st.Network.State == state && st.Network.Reason != "being applied"
	})
}

// refusedCall is the refusal of a call that must not succeed.
func refusedCall(t *testing.T, m *machine, name string, req any) string {
	t.Helper()
	var out map[string]any
	err := m.c.Call(context.Background(), name, req, &out)
	if err == nil {
		t.Fatalf("%s was not refused: %v", name, out)
	}
	return err.Error()
}

// Two real daemons, networking off. A person gives one permission on each
// and leaves; an agent on each does the rest over the socket, with the
// room side restarted between the invite and the join. The room is
// shared, text crosses, and status, the page and the log say who was let
// in and by what, until it is dismissed on the page.
//
// Requirements: P3
func TestAllowTwoDaemonsAreConnectedWithNobodyPresent(t *testing.T) {
	log := captureLog(t)
	a, b, c := newMachineWith(t, "a", nil), newMachineWith(t, "b", nil), newMachine(t, "c")
	room := call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "gpu"}).ID
	const threeDays = 3 * 24 * 3600
	if got := refusedCall(t, a, "allow/offer", localapi.AllowReq{Room: "gpu", Seconds: threeDays}); !strings.Contains(got, "full id") {
		t.Fatalf("three days without an id: %s", got)
	}
	pa, _ := a.allow(localapi.AllowReq{Room: "gpu", Machines: []string{b.node}, Seconds: threeDays})
	pb, _ := b.allow(localapi.AllowReq{Join: true, Machines: []string{node.Fingerprint(a.node)}, Seconds: threeDays})

	// Nobody is present from here on.
	a.allowedNet(node.NetworkOn)
	b.allowedNet(node.NetworkOutbound)
	inv := call[localapi.InviteResp](a, "allow/invite", localapi.AllowInviteReq{By: "claude-gpu", Room: "gpu"})
	a.stop()
	a.start()
	if got := refusedCall(t, c, "room/join", localapi.JoinReq{Token: inv.Token}); !strings.Contains(got, node.CodeBadSecret) {
		t.Fatalf("another computer's open: %s", got)
	}
	o := call[localapi.AcceptResp](b, "allow/join", localapi.AllowJoinReq{By: "codex-lab", Token: inv.Token, WaitMS: 60000})
	if o.State != node.JoinStateSigned || o.Role != node.RoleMember {
		t.Fatalf("join: %+v", o)
	}
	for _, m := range []*machine{a, b} {
		rl := call[localapi.RoomsResp](m, "room/list", localapi.RoomListReq{Room: room}).Rooms
		if len(rl) != 1 || len(rl[0].Members) != 2 || slices.ContainsFunc(rl[0].Members, func(x localapi.Member) bool { return x.Admin != (x.Node == a.node) }) {
			t.Fatalf("members: %+v", rl)
		}
	}
	from, to := b.agent("codex-lab"), a.agent("claude-gpu")
	call[localapi.SendResp](b, "send", localapi.SendReq{Agent: from, Room: room, Text: "connected"})
	eventually(t, "b's text on a", func() bool {
		in := call[localapi.InboxResp](a, "inbox", localapi.InboxReq{Agent: to, Room: room})
		return slices.ContainsFunc(in.Entries, func(e localapi.Entry) bool { return e.Text == "connected" })
	})

	if got := refusedCall(t, a, "allow/invite", localapi.AllowInviteReq{Room: "gpu"}); !strings.Contains(got, node.ErrNoPermission.Msg) || strings.Contains(got, "a2p2 allow") {
		t.Fatalf("once used up: %s", got)
	}
	if l := log.String(); !strings.Contains(l, "computer let in by your permission of ") || !strings.Contains(l, b.node) {
		t.Fatalf("the log does not say who was let in:\n%s", l)
	}
	var page struct {
		Status localapi.Status `json:"status"`
	}
	a.ui("GET", "/api/state", nil, &page)
	if ps := page.Status.Permissions; len(ps) != 1 || ps[0].ID != pa.ID || !ps[0].New ||
		!strings.Contains(strings.Join(ps[0].Lines, "\n"), b.node) {
		t.Fatalf("the page: %+v", page.Status.Permissions)
	}
	if code := a.ui("POST", "/api/permission/dismiss", localapi.AllowDismissReq{ID: pa.ID, Rev: page.Status.Permissions[0].Rev}, nil); code != 200 {
		t.Fatalf("dismiss: %d", code)
	}
	if ps := call[localapi.Status](a, "status", localapi.Empty{}).Permissions; len(ps) != 0 {
		t.Fatalf("after dismissing: %+v", ps)
	}
	if ps := call[localapi.Status](b, "status", localapi.Empty{}).Permissions; len(ps) != 1 || ps[0].ID != pb.ID || ps[0].Open {
		t.Fatalf("b's record: %+v", ps)
	}
}

// The daemon applies by itself what the end of an unused permission does
// to networking, and then refuses what the permission covered.
func TestAllowStoppedUnusedClosesThePortAgain(t *testing.T) {
	a := newMachineWith(t, "a", nil)
	call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "gpu"})
	a.allow(localapi.AllowReq{Room: "gpu"})
	a.allowedNet(node.NetworkOn)
	r := call[localapi.PermissionsResp](a, "allow/stop", localapi.AllowStopReq{})
	if len(r.Permissions) != 1 || r.Permissions[0].Open {
		t.Fatalf("stop: %+v", r)
	}
	a.applied(node.NetworkOff)
	for name, req := range map[string]any{"allow/net": localapi.AllowNetReq{}, "allow/invite": localapi.AllowInviteReq{Room: "gpu"},
		"allow/join": localapi.AllowJoinReq{Token: "a2p2:x"}} {
		if got := refusedCall(t, a, name, req); name != "allow/join" && !strings.Contains(got, node.ErrNoPermission.Msg) {
			t.Errorf("%s after the end: %s", name, got)
		}
	}
}

// A configured link listener is another address than the one the person
// was shown: networking turned on under a permission does not serve it.
// The person's own net on does.
func TestAllowNetworkingServesNoLinkListener(t *testing.T) {
	log, addr := captureLog(t), freeAddr(t)
	m := newMachineWith(t, "a", func(home string) {
		if err := SaveConfig(home, Config{Name: "a", UI: "127.0.0.1:0", LinkListen: addr}); err != nil {
			t.Fatal(err)
		}
	})
	call[localapi.Room](m, "room/create", localapi.RoomReq{Room: "gpu"})
	m.allow(localapi.AllowReq{Room: "gpu"})
	m.allowedNet(node.NetworkOn)
	if _, err := linkHello(t, addr, m.node); err == nil {
		t.Fatal("the link listener runs under a permission")
	}
	if !strings.Contains(log.String(), "link listener not started: networking was turned on under a setup permission") {
		t.Fatal("the log does not say why")
	}
	m.decide(localapi.NetReq{State: node.NetworkOn, Listen: m.ln.ln.Addr().String()})
	eventually(t, "the link listener", func() bool {
		_, err := linkHello(t, addr, m.node)
		return err == nil
	})
}

// A daemon started long after the end of an unused permission does not
// open, not even for a moment, the port that permission had opened.
func TestAllowStartAfterTheEndOpensNoPort(t *testing.T) {
	log := captureLog(t)
	a := newMachineWith(t, "a", nil)
	call[localapi.Room](a, "room/create", localapi.RoomReq{Room: "gpu"})
	_, expires := a.allow(localapi.AllowReq{Room: "gpu", Seconds: 3})
	a.allowedNet(node.NetworkOn)
	a.stop()
	end, err := time.Parse(time.RFC3339, expires)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Until(end) + time.Second)
	before := len(log.String())
	a.start()
	a.applied(node.NetworkOff)
	if l := log.String()[before:]; strings.Contains(l, "network=on") || !strings.Contains(l, "network=off") {
		t.Fatalf("the daemon started with networking on:\n%s", l)
	}
}
