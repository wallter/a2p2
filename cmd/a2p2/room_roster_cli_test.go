package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestLiteralRoomNamedAllAndEveryRoomAndRoomTagInMultiRoomOutput(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	ctx := t.Context()
	if _, err := d.s.CreateRoom(ctx, "all"); err != nil {
		t.Fatal(err)
	}
	registerBob(t, d)
	alice, err := d.s.Register(ctx, "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Send(ctx, node.SendInput{Agent: alice.ID, Room: "all", Text: "only in literal all room", To: []string{"bob"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Send(ctx, node.SendInput{Agent: alice.ID, Room: "local", Text: "local needle", To: []string{"bob"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Send(ctx, node.SendInput{Agent: alice.ID, Room: "team", Text: "team needle", To: []string{"bob"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Send(ctx, node.SendInput{Agent: alice.ID, Room: "team", Text: "team skipped post"}); err != nil {
		t.Fatal(err)
	}

	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "all")
	if err != nil || !strings.Contains(out, "only in literal all room") || strings.Contains(out, "team needle") ||
		strings.Contains(out, "local needle") || strings.Contains(out, "[room:") {
		t.Fatalf("literal --room all read: %q %v", out, err)
	}

	out, _, err = d.run(t, false, "", "inbox", "--as", "bob", "--peek")
	if err != nil || strings.Contains(out, "only in literal all room") || !strings.Contains(out, "local needle") ||
		!strings.Contains(out, "team needle") || !strings.Contains(out, "[room:local]") || !strings.Contains(out, "[room:team]") {
		t.Fatalf("after literal --room all read, other rooms should still be unread: %q %v", out, err)
	}

	out, _, err = d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--room", "local", "--room", "team")
	if err != nil || !strings.Contains(out, "[room:local]") || !strings.Contains(out, "[room:team]") {
		t.Fatalf("inbox multi --room: %q %v", out, err)
	}

	out, _, err = d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--room", "team")
	if err != nil || strings.Contains(out, "[room:") {
		t.Fatalf("single-room inbox should not tag room: %q %v", out, err)
	}

	out, _, err = d.run(t, false, "", "wait", "--as", "bob", "--wait", "5", "--print")
	if err != nil || !strings.Contains(out, "[room:local]") || !strings.Contains(out, "[room:team]") {
		t.Fatalf("wait --print: %q %v", out, err)
	}

	out, _, err = d.run(t, false, "", "history", "needle")
	if err != nil || !strings.Contains(out, "[room:local]") || !strings.Contains(out, "[room:team]") {
		t.Fatalf("multi-room history search: %q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "history", "--room", "team", "needle")
	if err != nil || strings.Contains(out, "[room:") {
		t.Fatalf("single-room history search should not tag room: %q %v", out, err)
	}
	out, _, err = d.run(t, false, "", "history", "--as", "bob", "--skipped")
	if err != nil || !strings.Contains(out, "[room:team]") {
		t.Fatalf("multi-room history --skipped: %q %v", out, err)
	}
}

func TestRoomListShowsAgentRosterAndListeningState(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	ctx := t.Context()
	alice, err := d.s.Register(ctx, "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.s.Send(ctx, node.SendInput{Agent: alice.ID, Room: "team", Text: "roster check"}); err != nil {
		t.Fatal(err)
	}

	waitCtx, cancelWait := context.WithCancel(ctx)
	waitDone := make(chan struct{})
	go func() {
		defer close(waitDone)
		var resp localapi.InboxResp
		_ = d.cl.Call(waitCtx, "inbox_wait", localapi.InboxReq{Agent: alice.ID, Room: "team", WaitMS: 60000}, &resp)
	}()
	defer func() {
		cancelWait()
		<-waitDone
	}()
	d.untilListening(t, "alice")

	jall, _, err := d.run(t, false, "", "room", "list", "--json")
	if err != nil {
		t.Fatalf("unscoped room list json: %v", err)
	}
	var allResp localapi.RoomsResp
	if err := json.Unmarshal([]byte(jall), &allResp); err != nil {
		t.Fatalf("unscoped room list decode: %v", err)
	}
	for _, r := range allResp.Rooms {
		if len(r.Agents) != 0 {
			t.Fatalf("unscoped room list should not populate agents: %+v", r.Agents)
		}
	}

	jout, _, err := d.run(t, false, "", "room", "list", "team", "--json")
	if err != nil {
		t.Fatalf("room list json: %v", err)
	}
	var resp localapi.RoomsResp
	if err := json.Unmarshal([]byte(jout), &resp); err != nil || len(resp.Rooms) != 1 || len(resp.Rooms[0].Agents) != 1 ||
		resp.Rooms[0].Agents[0].Agent != alice.ID || !resp.Rooms[0].Agents[0].Listening {
		t.Fatalf("room list json agents: %s %v", jout, err)
	}

	out, _, err := d.run(t, false, "", "room", "list", "team")
	if err != nil || !strings.Contains(out, "  agents\n") || !strings.Contains(out, alice.ID) || !strings.Contains(out, ", listening") {
		t.Fatalf("room list text:\n%s\nerr=%v", out, err)
	}
}
