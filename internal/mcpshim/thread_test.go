package mcpshim

import (
	"context"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

type netDaemon struct {
	*testDaemon
	node string
}

func (d *netDaemon) call(name string, req, resp any) {
	d.t.Helper()
	if err := d.c.Call(context.Background(), name, req, resp); err != nil {
		d.t.Fatalf("%s: %v", name, err)
	}
}

func newNetDaemon(t *testing.T, name string) *netDaemon {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	d := &netDaemon{testDaemon: newTestDaemon(t, name)}
	var st localapi.Status
	d.call("status", nil, &st)
	d.node = st.Node

	var res localapi.NetResp
	d.call("net", localapi.NetReq{State: node.NetworkOn, Listen: addr}, &res)
	until(t, "the daemon to apply networking on", func() bool {
		var st localapi.Status
		err := d.c.Call(context.Background(), "status", localapi.Empty{}, &st)
		return err == nil && st.Network.Request == res.Request && st.Network.Reason != "being applied" &&
			st.Network.State == node.NetworkOn
	})
	return d
}

func pairDaemons(t *testing.T, room string) (*netDaemon, *netDaemon) {
	t.Helper()
	return pairDaemonsWith(t, room, false, nil)
}

func pairDaemonsWith(t *testing.T, room string, history bool, before func(a *netDaemon)) (*netDaemon, *netDaemon) {
	t.Helper()
	a, b := newNetDaemon(t, "alpha"), newNetDaemon(t, "beta")
	var r localapi.Room
	a.call("room/create", localapi.RoomReq{Room: room}, &r)
	if before != nil {
		before(a)
	}
	var tok localapi.InviteResp
	a.call("room/invite", localapi.InviteReq{Room: room, History: history}, &tok)
	var pv localapi.PreviewResp
	b.call("room/join", localapi.JoinReq{Token: tok.Token}, &pv)
	var acc localapi.AcceptResp
	b.call("room/join/accept", localapi.AcceptReq{Token: tok.Token, Preview: pv.Preview}, &acc)
	var qs localapi.RequestsResp
	a.call("requests", nil, &qs)
	i := slices.IndexFunc(qs.Requests, func(q localapi.Request) bool { return q.Node == b.node })
	if i < 0 {
		t.Fatalf("requests = %+v", qs)
	}
	var cf localapi.ConfirmResp
	a.call("confirm", localapi.ConfirmReq{ID: qs.Requests[i].ID, Text: qs.Requests[i].Text, Approve: true}, &cf)
	if cf.State != store.RequestApproved {
		t.Fatalf("confirm = %+v", cf)
	}
	until(t, "the joiner to hold the room", func() bool {
		var rl localapi.RoomsResp
		err := b.c.Call(context.Background(), "room/list", localapi.RoomListReq{Room: room}, &rl)
		return err == nil && len(rl.Rooms) == 1 && len(rl.Rooms[0].Members) == 2
	})
	return a, b
}

func until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(60 * time.Second); !cond(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func waitFor(t *testing.T, cs *mcp.ClientSession, text string) localapi.Entry {
	t.Helper()
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); {
		for _, e := range parseEntries(t, ok(t, cs, "inbox", map[string]any{"wait_seconds": 5})) {
			if e.Text == text {
				return e
			}
		}
	}
	t.Fatalf("%q never arrived", text)
	return localapi.Entry{}
}

func TestReplyReachesEveryoneWhoPostedInTheThreadAcrossMachines(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	a, b := pairDaemons(t, "team")
	lead, bob, carol := connect(t, a.c, "lead"), connectAll(t, b.c, "bob"), connectAll(t, b.c, "carol")
	leadID, bobID, carolID := agentID(t, lead), agentID(t, bob), agentID(t, carol)

	kick := idOf(t, ok(t, lead, "send", map[string]any{"text": "kickoff", "room": "team"}))
	waitFor(t, bob, "kickoff")
	waitFor(t, carol, "kickoff")

	r := parse(t, ok(t, bob, "reply", map[string]any{"id": kick, "text": "bob finds"}))
	if !slices.Equal(r.To, []string{leadID}) {
		t.Fatalf("first reply = %+v", r)
	}
	waitFor(t, lead, "bob finds")

	r = parse(t, ok(t, carol, "reply", map[string]any{"id": kick, "text": "carol answers"}))
	if len(r.To) != 2 || !slices.Contains(r.To, leadID) || !slices.Contains(r.To, bobID) {
		t.Fatalf("carol's reply = %+v", r)
	}
	waitFor(t, lead, "carol answers")
	waitFor(t, bob, "carol answers")

	r = parse(t, ok(t, lead, "reply", map[string]any{"id": r.ID, "text": "lead wraps up"}))
	if len(r.To) != 2 || !slices.Contains(r.To, carolID) || !slices.Contains(r.To, bobID) {
		t.Fatalf("lead's reply = %+v", r)
	}
	waitFor(t, bob, "lead wraps up")
	waitFor(t, carol, "lead wraps up")

	r = parse(t, ok(t, bob, "reply", map[string]any{"id": kick, "text": "just lead", "to": []string{leadID}}))
	if !slices.Equal(r.To, []string{leadID}) {
		t.Fatalf("narrowed = %+v", r)
	}
	waitFor(t, lead, "just lead")
	if es := parseEntries(t, ok(t, carol, "inbox", nil)); slices.ContainsFunc(es, func(e localapi.Entry) bool { return e.Text == "just lead" }) {
		t.Fatalf("carol got a reply not addressed to her: %+v", es)
	}
}

func TestSendWithReplyToAndNoToStillAddressesOnlyTheParentsAuthor(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b, k := connect(t, c, "alice"), connect(t, c, "bob"), connect(t, c, "carol")
	alice, _, carol := agentID(t, a), agentID(t, b), agentID(t, k)
	kick := idOf(t, ok(t, a, "send", map[string]any{"text": "kickoff"}))
	ok(t, k, "reply", map[string]any{"id": kick, "text": "carol was here"})
	for _, args := range []map[string]any{
		{"text": "direct", "to": []string{alice}, "ask_handled": true},
		{"text": "reply", "reply_to": kick, "ask_handled": true},
	} {
		if msg, failed := call(t, b, "send", args); !failed || !strings.Contains(msg, "omit ask_handled") {
			t.Fatalf("addressed send: %s", msg)
		}
	}
	r := parse(t, ok(t, b, "send", map[string]any{"text": "plain reply", "reply_to": kick}))
	if !slices.Equal(r.To, []string{alice}) {
		t.Fatalf("send reply_to = %+v", r)
	}
	r = parse(t, ok(t, b, "reply", map[string]any{"id": kick, "text": "tool reply"}))
	if len(r.To) != 2 || !slices.Contains(r.To, alice) || !slices.Contains(r.To, carol) {
		t.Fatalf("reply tool = %+v", r)
	}
	r = parse(t, ok(t, b, "send", map[string]any{"text": "review", "reply_to": kick, "to": []string{"everyone"}, "ask_handled": true}))
	if !slices.Equal(r.To, []string{"everyone"}) {
		t.Fatalf("room-wide reply = %+v", r)
	}
	var sr localapi.SendResp
	if err := c.Call(context.Background(), "send", localapi.SendReq{Agent: alice, Text: "cli", ReplyTo: kick}, &sr); err != nil ||
		len(sr.To) != 1 || !strings.HasPrefix(sr.To[0], "alice@") {
		t.Fatalf("local send reply_to = %+v %v", sr, err)
	}
}
