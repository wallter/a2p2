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
	"github.com/wallter/a2p2/internal/surfacetest"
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
	surfacetest.Eventually(t, 60*time.Second, "the daemon to apply networking on", func() bool {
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
	// The daemon would see the answer only at its next scan, seconds later.
	b.call("room/join/accept", localapi.AcceptReq{Token: tok.Token, Preview: pv.Preview}, &acc)
	surfacetest.Eventually(t, 60*time.Second, "the joiner to hold the room", func() bool {
		var rl localapi.RoomsResp
		err := b.c.Call(context.Background(), "room/list", localapi.RoomListReq{Room: room}, &rl)
		return err == nil && len(rl.Rooms) == 1 && len(rl.Rooms[0].Members) == 2
	})
	return a, b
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

func TestAReplyGoesToItsAuthorAndToAllAcrossMachines(t *testing.T) {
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

	r = parse(t, ok(t, carol, "reply", map[string]any{"id": kick, "text": "to the lead"}))
	if !slices.Equal(r.To, []string{leadID}) || !strings.Contains(r.Note, "Not told: "+bobID) {
		t.Fatalf("carol's reply = %+v", r)
	}
	r = parse(t, ok(t, carol, "reply", map[string]any{"id": kick, "text": "carol answers", "to": []string{"all"}}))
	if len(r.To) != 2 || !slices.Contains(r.To, leadID) || !slices.Contains(r.To, bobID) {
		t.Fatalf("carol's reply = %+v", r)
	}
	waitFor(t, lead, "carol answers")
	waitFor(t, bob, "carol answers")

	r = parse(t, ok(t, lead, "reply", map[string]any{"id": r.ID, "text": "lead wraps up", "to": []string{"all"}}))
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

func TestSendWithReplyToAddressesAsReplyDoes(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b, k := connect(t, c, "alice"), connect(t, c, "bob"), connect(t, c, "carol")
	alice := agentID(t, a)
	kick := idOf(t, ok(t, a, "send", map[string]any{"text": "kickoff"}))
	ok(t, k, "reply", map[string]any{"id": kick, "text": "carol was here"})
	r := parse(t, ok(t, b, "send", map[string]any{"text": "plain reply", "reply_to": kick}))
	if !slices.Equal(r.To, []string{alice}) {
		t.Fatalf("send reply_to = %+v", r)
	}
	r = parse(t, ok(t, b, "reply", map[string]any{"id": kick, "text": "tool reply"}))
	if !slices.Equal(r.To, []string{alice}) {
		t.Fatalf("reply tool = %+v", r)
	}
	r = parse(t, ok(t, b, "send", map[string]any{"text": "review", "reply_to": kick, "to": []string{"everyone"}}))
	if len(r.To) != 0 {
		t.Fatalf("room-wide reply = %+v", r)
	}
	var sr localapi.SendResp
	if err := c.Call(context.Background(), "send", localapi.SendReq{Agent: alice, Text: "cli", ReplyTo: kick}, &sr); err != nil ||
		len(sr.To) != 2 || slices.Contains(sr.To, alice) {
		t.Fatalf("a reply to one's own room post goes to those of the thread = %+v %v", sr, err)
	}
}
