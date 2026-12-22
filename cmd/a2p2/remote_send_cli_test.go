package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestCLIRemoteSendAndSendFilesEchoAutoResolvedRoom(t *testing.T) {
	t.Parallel()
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
