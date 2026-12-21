package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestCLIRemoteSendAndSendFilesEchoAutoResolvedRoom(t *testing.T) {
	ctx := context.Background()
	p := surfacetest.NewPair(t)
	if err := node.NewFiles(p.Here.Rooms, nil, node.FilesOpts{}).Start(ctx); err != nil {
		t.Fatal(err)
	}
	d := &daemonForCLI{cl: p.Here.C, s: p.Here.S}
	farTarget := "bob@" + p.Far.ID[:8]

	src := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(src, []byte("hello remote file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Here.S.Register(ctx, "test", "alice", "/w/alice"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--to", "bob@deadbeef", "unknown"); err == nil ||
		!strings.Contains(err.Error(), "names no machine") || !strings.Contains(err.Error(), "shared room") {
		t.Fatalf("0 matching rooms: %v", err)
	}

	out, serr, err := d.run(t, false, "", "send", "--as", "alice", "--to", farTarget, "hi remote")
	if err != nil || strings.TrimSpace(out) == "" || !strings.Contains(serr, "in room team") {
		t.Fatalf("1 matching room send: out=%q stderr=%q err=%v", out, serr, err)
	}

	out, serr, err = d.run(t, false, "", "send", "--as", "alice", "--room", "team", "--to", farTarget, "explicit room")
	if err != nil || strings.TrimSpace(out) == "" || strings.Contains(serr, "in room team") {
		t.Fatalf("explicit --room should not echo auto-resolved room: out=%q stderr=%q err=%v", out, serr, err)
	}

	out, serr, err = d.run(t, false, "", "send", "--as", "alice", "--to", farTarget, "--file", src, "file remote")
	if err != nil || strings.TrimSpace(out) == "" || !strings.Contains(serr, "in room team") {
		t.Fatalf("1 matching room send --file: out=%q stderr=%q err=%v", out, serr, err)
	}

	r2, err := p.Far.S.CreateRoom(ctx, "ops")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := p.Far.S.Invite(ctx, r2.ID, node.RoleMember, true)
	if err != nil {
		t.Fatal(err)
	}
	pv, err := p.Here.S.JoinPreview(ctx, inv.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Here.S.JoinAccept(ctx, inv.Token, pv.ID, 0); err != nil {
		t.Fatal(err)
	}
	qs, err := p.Far.S.Waiting(ctx)
	if err != nil || len(qs) != 1 {
		t.Fatalf("waiting requests: %+v %v", qs, err)
	}
	if _, err := p.Far.S.Confirm(ctx, qs[0].ID, true, false, "", qs[0].Text); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Here.S.JoinAccept(ctx, inv.Token, pv.ID, 0); err != nil {
		t.Fatal(err)
	}

	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--to", farTarget, "ambiguous"); err == nil ||
		!strings.Contains(err.Error(), "2 shared rooms") || !strings.Contains(err.Error(), "--room ROOM") {
		t.Fatalf("2 matching rooms send: %v", err)
	}
	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--to", farTarget, "--file", src, "ambiguous file"); err == nil ||
		!strings.Contains(err.Error(), "2 shared rooms") || !strings.Contains(err.Error(), "--room ROOM") {
		t.Fatalf("2 matching rooms send --file: %v", err)
	}
}

func extractThreadContinueArgs(t *testing.T, out string) []string {
	t.Helper()
	const prefix = "(more in thread: run a2p2 "
	idx := strings.Index(out, prefix)
	if idx < 0 {
		t.Fatalf("missing continuation hint in:\n%s", out)
	}
	rest := out[idx+len(prefix):]
	end := strings.Index(rest, ")")
	if end < 0 {
		t.Fatalf("unterminated continuation hint in:\n%s", out)
	}
	return strings.Fields(rest[:end])
}

func TestInboxThreadMaxBytesPagesAndPrintsExecutableContinuationHint(t *testing.T) {
	d := newDaemonForCLI(t)
	ctx := t.Context()
	alice, err := d.s.Register(ctx, "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	registerBob(t, d)

	root, err := d.s.Send(ctx, node.SendInput{Agent: alice.ID, Text: "root " + strings.Repeat("a", 600), To: []string{"bob"}})
	if err != nil {
		t.Fatal(err)
	}
	r1, err := d.s.Send(ctx, node.SendInput{Agent: alice.ID, ReplyTo: root.ID, To: []string{"bob"}, Text: "reply1 " + strings.Repeat("b", 600)})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := d.s.Send(ctx, node.SendInput{Agent: alice.ID, ReplyTo: r1.ID, To: []string{"bob"}, Text: "reply2 " + strings.Repeat("c", 600)})
	if err != nil {
		t.Fatal(err)
	}

	out1, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--thread", root.ID[:12], "--max-bytes", "1300")
	if err != nil {
		t.Fatalf("thread page 1 text: %v", err)
	}
	wantHint := "(more in thread: run a2p2 inbox --as bob --thread " + root.ID[:12] + " --after " + root.ID[:12] + " --max-bytes 1300)"
	if !strings.Contains(out1, wantHint) {
		t.Fatalf("page 1 missing hint %q:\n%s", wantHint, out1)
	}

	nextArgs := extractThreadContinueArgs(t, out1)
	out2, _, err := d.run(t, false, "", nextArgs[0], nextArgs[1:]...)
	if err != nil || !strings.Contains(out2, "reply1 ") {
		t.Fatalf("page 2 via printed hint %v: %q %v", nextArgs, out2, err)
	}
	if _, _, err := d.run(t, false, "", "ack", "--as", "bob", r1.ID[:12]); err != nil {
		t.Fatalf("bob should have a shown receipt for reply1 after running continuation command: %v", err)
	}

	nextArgs2 := extractThreadContinueArgs(t, out2)
	out3, _, err := d.run(t, false, "", nextArgs2[0], nextArgs2[1:]...)
	if err != nil || !strings.Contains(out3, "reply2 ") || strings.Contains(out3, "(more in thread:") {
		t.Fatalf("page 3 via printed hint %v: %q %v", nextArgs2, out3, err)
	}

	j1, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--thread", root.ID[:12], "--max-bytes", "1300", "--json")
	if err != nil {
		t.Fatalf("thread page 1 json: %v", err)
	}
	var p1 localapi.Entries
	if err := json.Unmarshal([]byte(j1), &p1); err != nil || len(p1.Entries) != 1 || p1.Entries[0].ID != root.ID || !p1.More {
		t.Fatalf("page 1 = %+v %v", p1, err)
	}
	j3, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--thread", root.ID[:12], "--after", r1.ID[:12], "--max-bytes", "1300", "--json")
	if err != nil {
		t.Fatalf("thread page 3 json: %v", err)
	}
	var p3 localapi.Entries
	if err := json.Unmarshal([]byte(j3), &p3); err != nil || len(p3.Entries) != 1 || p3.Entries[0].ID != r2.ID || p3.More {
		t.Fatalf("page 3 json = %+v %v", p3, err)
	}

	personOut, _, err := d.run(t, true, "", "inbox", "--thread", root.ID[:12], "--max-bytes", "1300")
	if err != nil || !strings.Contains(personOut, "run a2p2 inbox --person --thread "+root.ID[:12]) {
		t.Fatalf("person continuation hint: %q %v", personOut, err)
	}
}

func TestMixedVersionDaemonGuardsThreadMaxBytesAndInboxAllRoomsLevel(t *testing.T) {
	var threadCalls atomic.Int32
	strip := func(drop string) *daemonForCLI {
		return newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == localapi.Prefix+"thread" {
					threadCalls.Add(1)
				}
				if r.URL.Path != localapi.Prefix+"register" {
					h.ServeHTTP(w, r)
					return
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, r)
				var resp localapi.RegisterResp
				if err := json.Unmarshal(rec.Body.Bytes(), &resp); err == nil {
					resp.Features = slices.DeleteFunc(resp.Features, func(f string) bool { return f == drop })
					body, _ := json.Marshal(resp)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(rec.Code)
					_, _ = w.Write(body)
					return
				}
				w.WriteHeader(rec.Code)
				_, _ = w.Write(rec.Body.Bytes())
			})
		})
	}

	d1 := strip(localapi.FeatureThreadMaxBytes)
	alice, err := d1.s.Register(t.Context(), "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	root, err := d1.s.Send(t.Context(), node.SendInput{Agent: alice.ID, Text: "root", To: []string{"bob"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d1.run(t, false, "", "inbox", "--as", "bob", "--thread", root.ID[:12], "--max-bytes", "1300"); err == nil ||
		!localapi.IsVersion(err) || !strings.Contains(err.Error(), localapi.FeatureThreadMaxBytes) || threadCalls.Load() != 0 {
		t.Fatalf("expected version_mismatch before hitting thread route, got err=%v calls=%d", err, threadCalls.Load())
	}

	d2 := strip(localapi.FeatureDefaultLevel)
	if _, _, err := d2.run(t, false, "", "inbox", "--as", "worker", "--all-rooms", "--level", "none"); err == nil ||
		!localapi.IsVersion(err) || !strings.Contains(err.Error(), localapi.FeatureDefaultLevel) {
		t.Fatalf("expected version_mismatch naming %s, got %v", localapi.FeatureDefaultLevel, err)
	}
}

func TestLiteralRoomNamedAllAndAllRoomsFlagAndRoomTagInMultiRoomOutput(t *testing.T) {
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

	out, _, err = d.run(t, false, "", "inbox", "--as", "bob", "--peek", "--all-rooms")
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

	out, _, err = d.run(t, false, "", "wait", "--as", "bob", "--all-rooms", "--wait", "5", "--print")
	if err != nil || !strings.Contains(out, "[room:local]") || !strings.Contains(out, "[room:team]") {
		t.Fatalf("wait --all-rooms --print: %q %v", out, err)
	}

	if _, _, err := d.run(t, false, "", "wait", "--as", "bob", "--room", "all", "--all-rooms", "--wait", "5"); err == nil ||
		!strings.Contains(err.Error(), "not both") {
		t.Fatalf("wait --room all + --all-rooms: %v", err)
	}
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "all", "--all-rooms"); err == nil ||
		!strings.Contains(err.Error(), "not both") {
		t.Fatalf("inbox --room all + --all-rooms: %v", err)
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

func TestInboxLevelGuardRequiresRoomOrAllRooms(t *testing.T) {
	d := newDaemonForCLI(t)
	registerBob(t, d)

	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--level", "all"); err == nil ||
		!strings.Contains(err.Error(), "setting level requires --room ROOM, or pass --all-rooms") {
		t.Fatalf("inbox --level without room: %v", err)
	}
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "local", "--all-rooms", "--level", "all"); err == nil ||
		!strings.Contains(err.Error(), "not both") {
		t.Fatalf("inbox --room + --all-rooms: %v", err)
	}
	out, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--all-rooms", "--level", "all")
	if err != nil || !strings.Contains(out, "level all in local") || !strings.Contains(out, "level all in team") ||
		!strings.Contains(out, "default level for new rooms: all") {
		t.Fatalf("inbox --all-rooms --level all: %q %v", out, err)
	}
}

func TestWakeLineIncludesUTCTimestampAndStaleNotice(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 21, 14, 5, 9, 0, time.UTC)
	b := burst{
		unread: 2,
		newest: localapi.Entry{ID: strings.Repeat("ab", 32), From: "alice@1a2b3c4d", FromThisMachine: true, Text: "hi"},
	}
	got := wakeLine("bob", b, "5m", now)
	want := `2 unread for bob at 14:05:09Z (newest abababababab from alice@1a2b3c4d [this machine]: "hi", oldest 5m); read them with your inbox tool or a2p2 inbox --as bob (if your inbox is empty, this notice is stale)`
	if got != want {
		t.Fatalf("wakeLine = %q, want %q", got, want)
	}
}

func TestRoomListShowsAgentRosterAndListeningState(t *testing.T) {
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

func TestCLIErrorRewritesBadAgentIDFromDaemon(t *testing.T) {
	d := newDaemonForCLI(t)
	if _, err := d.s.Register(t.Context(), "test", "alice", "/w/alice"); err != nil {
		t.Fatal(err)
	}
	old := connectDaemon
	t.Cleanup(func() { connectDaemon = old })
	connectDaemon = func(context.Context, string) (*localapi.Client, error) { return d.cl, nil }
	err := run(t.Context(), "send", []string{"--as", "alice", "--to", "bad label@12345678", "hi"})
	if err == nil || !strings.Contains(err.Error(), "needs a full agent ID, such as human@1a2b3c4d") || strings.Contains(err.Error(), "as peers") {
		t.Fatalf("bad agent id error: %v", err)
	}
}
