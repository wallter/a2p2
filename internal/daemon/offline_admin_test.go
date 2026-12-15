package daemon

import (
	"slices"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// Requirements: T4
// The creator is the only admin in this room. A member that missed an
// admission must be able to learn it and exchange mail while the creator is offline.
func TestMembersCatchUpAndExchangeMailWithAllAdminsOffline(t *testing.T) {
	if testing.Short() {
		t.Skip("starts daemons")
	}
	admin := newMachine(t, "admin")
	b, c := newMachine(t, "beta"), newMachine(t, "gamma")
	room := call[localapi.Room](admin, "room/create", localapi.RoomReq{Room: "team"}).ID
	bea, cid := b.agent("bea"), c.agent("cid")
	// Resume each join at startup so setup need not wait for the periodic poll.
	member := localapi.InviteReq{Role: node.RoleMember}
	join(t, admin, b, room, member, true)
	join(t, admin, c, room, member, true)

	roster := func(m *machine) localapi.Room {
		t.Helper()
		rs := call[localapi.RoomsResp](m, "room/list", localapi.RoomListReq{Room: room}).Rooms
		if len(rs) != 1 || rs[0].ID != room || !slices.Equal(rs[0].Admins, []string{admin.node}) {
			t.Fatalf("expected one admin: %+v", rs)
		}
		return rs[0]
	}
	// A peer cannot supply another machine's loopback address (D71).
	// An accepted invite to a different room gives beta a direct route to
	// gamma without giving either machine admin rights in team.
	route := call[localapi.Room](c, "room/create", localapi.RoomReq{Room: "other"}).ID
	join(t, c, b, route, member, true)
	eventually(t, "beta to learn gamma's admission", func() bool { return len(roster(b).Members) == 3 })
	b.stop()
	d := newMachine(t, "delta")
	join(t, admin, d, room, member, true)
	knowsDelta := func(m *machine) bool {
		r := roster(m)
		return len(r.Members) == 4 && slices.ContainsFunc(r.Members, func(x localapi.Member) bool { return x.Node == d.node })
	}
	eventually(t, "gamma to learn delta's admission", func() bool { return knowsDelta(c) })
	// Only gamma can supply the missing signed membership entry.
	admin.stop()
	d.stop()
	b.start()
	eventually(t, "beta to learn delta's admission from gamma", func() bool { return knowsDelta(b) })

	// The separate room must not grant any power over team.
	for _, op := range []struct {
		route string
		req   any
	}{
		{"room/invite", localapi.InviteReq{Room: room, Role: node.RoleMember}},
		{"room/admin", localapi.MemberReq{Room: room, Node: b.node}},
		{"room/remove", localapi.MemberReq{Room: room, Node: b.node}},
	} {
		err := c.c.Call(t.Context(), op.route, op.req, nil)
		if err == nil {
			t.Fatalf("%s: ordinary member could initiate a membership change", op.route)
		}
		if refusal := localapi.RefusalOf(err); refusal.Code != node.ErrorNotAllowed || refusal.Retryable {
			t.Errorf("%s: expected a non-retryable not_allowed, got %+v", op.route, refusal)
		}
	}
	sent := call[localapi.SendResp](b, "send", localapi.SendReq{Room: room, Agent: bea, Text: "ready for review", To: []string{cid}})
	es := inboxWait(c, cid)
	if len(es) != 1 || es[0].Room != room || es[0].ID != sent.ID || es[0].FromNode != b.node || es[0].Text != "ready for review" {
		t.Fatalf("delivery: %+v", es)
	}
	reply := call[localapi.SendResp](c, "send", localapi.SendReq{Agent: cid, ReplyTo: sent.ID, Text: "reviewed"})
	call[localapi.AckResp](c, "ack", localapi.AckReq{Agent: cid, ID: sent.ID})
	es = inboxWait(b, bea)
	if len(es) != 1 || es[0].Room != room || es[0].ID != reply.ID || es[0].Parent != sent.ID ||
		es[0].FromNode != c.node || es[0].Text != "reviewed" {
		t.Fatalf("reply: %+v", es)
	}
	eventually(t, "handled report to reach beta", func() bool {
		tr := call[localapi.TraceResp](b, "trace", localapi.IDReq{ID: sent.ID})
		return tr.Room == room && len(tr.Handled) == 1 && tr.Handled[0].Agent == cid
	})
}
