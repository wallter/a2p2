package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
)

func TestReplySendsToThreadAndMarksOriginalHandled(t *testing.T) {
	d := newDaemonForCLI(t)
	if _, err := d.s.Register(t.Context(), "test", "bob", "/w/bob"); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "--to", "bob", "check this")
	if err != nil {
		t.Fatal(err)
	}
	origID := strings.TrimSpace(out)
	if _, _, err := d.run(t, false, "", "send", "--as", "carol", "--room", "team", "--reply-to", origID, "cc me"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team"); err != nil {
		t.Fatal(err)
	}

	out, serr, err := d.run(t, false, "", "reply", "--as", "bob", origID, "on it")
	if err != nil {
		t.Fatalf("reply: %v\nstderr: %s", err, serr)
	}
	replyID := strings.TrimSpace(out)
	if len(replyID) != 12 {
		t.Fatalf("expected 12-char short id, got %q", replyID)
	}
	if !strings.Contains(serr, "handled, report ") {
		t.Fatalf("expected handled report on stderr, got %q", serr)
	}

	histOut, _, err := d.run(t, false, "", "history", "--room", "team", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var hist localapi.Entries
	if err := json.Unmarshal([]byte(histOut), &hist); err != nil {
		t.Fatal(err)
	}
	var found *localapi.Entry
	for i := range hist.Entries {
		if strings.HasPrefix(hist.Entries[i].ID, replyID) {
			found = &hist.Entries[i]
		}
	}
	if found == nil {
		t.Fatalf("reply %s not found in history", replyID)
	}
	hasAlice := slices.ContainsFunc(found.To, func(s string) bool { return strings.HasPrefix(s, "alice@") })
	hasCarol := slices.ContainsFunc(found.To, func(s string) bool { return strings.HasPrefix(s, "carol@") })
	if !hasAlice || !hasCarol {
		t.Fatalf("expected thread recipients alice and carol, got %v", found.To)
	}

	traceOut, _, err := d.run(t, false, "", "trace", origID, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var tr localapi.TraceResp
	if err := json.Unmarshal([]byte(traceOut), &tr); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(tr.Handled, func(h localapi.Handled) bool { return strings.HasPrefix(h.Agent, "bob@") }) {
		t.Fatalf("expected bob in handled trace, got %+v", tr.Handled)
	}
}

func TestReplyJSONAndRoomPostWithoutAskHandled(t *testing.T) {
	d := newDaemonForCLI(t)
	out, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "room broadcast")
	if err != nil {
		t.Fatal(err)
	}
	origID := strings.TrimSpace(out)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team"); err != nil {
		t.Fatal(err)
	}

	jout, _, err := d.run(t, false, "", "reply", "--as", "bob", "--json", origID, "noted")
	if err != nil {
		t.Fatalf("reply to room post failed: %v", err)
	}
	var resp replyResp
	if err := json.Unmarshal([]byte(jout), &resp); err != nil {
		t.Fatalf("invalid json %q: %v", jout, err)
	}
	if resp.ID == "" || resp.Handled != "" || !strings.Contains(resp.HandledReport, "room post did not ask") {
		t.Fatalf("unexpected room-post reply json: %+v", resp)
	}

	out2, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "--to", "bob", "direct task")
	if err != nil {
		t.Fatal(err)
	}
	directID := strings.TrimSpace(out2)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team"); err != nil {
		t.Fatal(err)
	}
	jout2, _, err := d.run(t, false, "", "reply", "--as", "bob", "--json", directID, "done")
	if err != nil {
		t.Fatalf("reply direct json: %v", err)
	}
	var resp2 replyResp
	if err := json.Unmarshal([]byte(jout2), &resp2); err != nil {
		t.Fatalf("invalid json %q: %v", jout2, err)
	}
	if resp2.ID == "" || resp2.Handled == "" || !strings.Contains(resp2.HandledReport, "marked handled") {
		t.Fatalf("unexpected direct reply json: %+v", resp2)
	}
}

func TestReplyStdinFlagsAndUsageErrors(t *testing.T) {
	d := newDaemonForCLI(t)
	if _, err := d.s.Register(t.Context(), "test", "bob", "/w/bob"); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "--to", "bob", "ping")
	if err != nil {
		t.Fatal(err)
	}
	origID := strings.TrimSpace(out)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team"); err != nil {
		t.Fatal(err)
	}

	in, err := os.CreateTemp(t.TempDir(), "reply-in")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if _, err := in.WriteString("piped body\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	oldIn := os.Stdin
	os.Stdin = in
	replyOut, _, err := d.run(t, false, "", "reply", "--as", "bob", "--client-ref", "k1", origID)
	os.Stdin = oldIn
	if err != nil || len(strings.TrimSpace(replyOut)) != 12 {
		t.Fatalf("piped reply: %q %v", replyOut, err)
	}
	hist, _, err := d.run(t, false, "", "history", "--room", "team")
	if err != nil || !strings.Contains(hist, "piped body") {
		t.Fatalf("history missing piped reply: %q %v", hist, err)
	}

	if _, _, err := d.run(t, false, "", "reply", origID, "no terminal"); !errors.Is(err, errNoTerminal) {
		t.Fatalf("expected errNoTerminal without --as/--person, got %v", err)
	}
	for _, args := range [][]string{
		{"--as", "bob"},
		{"--as", "bob", origID},
		{"--as", "bob", "-", "text"},
		{"--as", "bob", "--to", "alice", "--to", "everyone", origID, "hi"},
		{"--as", "bob", "--client-ref", "k2", "--file", "a.txt", origID, "hi"},
	} {
		if _, _, err := d.run(t, true, "", "reply", args...); !errors.Is(err, errUsage) {
			t.Errorf("reply %v: want errUsage, got %v", args, err)
		}
	}
}

func TestSearchAndHistoryWithoutActorDoNotRegisterStrayLabels(t *testing.T) {
	d := newDaemonForCLI(t)
	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "findable token"); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(t.TempDir(), "ephemeral-proj")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	inShell(t, map[string]string{"CLAUDECODE": "1", "CLAUDE_PROJECT_DIR": dir})

	out, serr, err := d.run(t, false, "", "search", "findable")
	if err != nil || !strings.Contains(out, "findable token") || strings.Contains(serr, "acting as") {
		t.Fatalf("search in agent shell: out=%q serr=%q err=%v", out, serr, err)
	}
	out, serr, err = d.run(t, false, "", "history", "--room", "team")
	if err != nil || !strings.Contains(out, "findable token") || strings.Contains(serr, "acting as") {
		t.Fatalf("history in agent shell: out=%q serr=%q err=%v", out, serr, err)
	}

	stOut, _, err := d.run(t, false, "", "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stOut, "claude-ephemeral-proj") {
		t.Fatalf("search/history registered stray label in status: %s", stOut)
	}

	if _, _, err := d.run(t, false, "", "search", "--as", "", "findable"); !errors.Is(err, errUsage) {
		t.Fatalf("search --as '': want errUsage, got %v", err)
	}

	_, serr, err = d.run(t, false, "", "history", "--skipped", "--room", "team")
	if err != nil || !strings.Contains(serr, "acting as claude-ephemeral-proj@") {
		t.Fatalf("history --skipped should still resolve shell actor: serr=%q err=%v", serr, err)
	}
}

func TestHistoryAndSearchWarnWhenNExceedsLimit(t *testing.T) {
	d := newDaemonForCLI(t)
	for _, args := range [][]string{
		{"history", "--room", "team", "-n", "501"},
		{"search", "-n", "600", "anything"},
	} {
		_, serr, err := d.run(t, false, "", args[0], args[1:]...)
		if err != nil || !strings.Contains(serr, "exceeds the 500-message limit") {
			t.Fatalf("%v: serr=%q err=%v", args, serr, err)
		}
	}
}

func TestInstallDryRunJSONWritesStructuredJSON(t *testing.T) {
	oldExec := executablePath
	executablePath = func() (string, error) { return "/opt/bin/a2p2", nil }
	t.Cleanup(func() { executablePath = oldExec })

	oldOut := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	c := newCmd(context.Background(), "install")
	runErr := runInstall(c, "install", []string{"claude", "--dry-run", "--json"}, func(name string, o harness.Options) (string, error) {
		if name != "claude" || !o.DryRun || o.Binary != "/opt/bin/a2p2" {
			return "", errors.New("unexpected install options")
		}
		return "would register MCP server\nset A2P2_NAME", nil
	})
	_ = w.Close()
	os.Stdout = oldOut
	var buf strings.Builder
	b := make([]byte, 4096)
	for {
		n, rerr := r.Read(b)
		if n > 0 {
			buf.Write(b[:n])
		}
		if rerr != nil {
			break
		}
	}
	_ = r.Close()
	if runErr != nil {
		t.Fatalf("install --dry-run --json: %v (stdout=%q)", runErr, buf.String())
	}
	var got installReport
	if err := json.Unmarshal([]byte(buf.String()), &got); err != nil {
		t.Fatalf("invalid json %q: %v", buf.String(), err)
	}
	if got.Action != "install" || got.Harness != "claude" || !got.DryRun || !strings.Contains(got.Report, "A2P2_NAME") {
		t.Fatalf("unexpected install json: %+v", got)
	}
}
