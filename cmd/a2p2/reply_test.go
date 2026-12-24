package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestReplySendsToThreadAndMarksOriginalHandled(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	if resp.ID == "" || resp.Handled != "" || resp.HandledReport != "" || strings.Contains(jout, "handled") {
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
	if resp2.ID == "" || len(resp2.Handled) != 64 || !strings.Contains(resp2.HandledReport, "marked handled") {
		t.Fatalf("unexpected direct reply json (want full 64-char handled id): %+v", resp2)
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

	out, serr, err := d.run(t, false, "", "history", "findable")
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

	if _, _, err := d.run(t, false, "", "history", "--as", "", "findable"); !errors.Is(err, errUsage) {
		t.Fatalf("search --as '': want errUsage, got %v", err)
	}

	_, serr, err = d.run(t, false, "", "history", "--skipped", "--room", "team")
	if err != nil || !strings.Contains(serr, "acting as claude-ephemeral-proj@") {
		t.Fatalf("history --skipped should still resolve shell actor: serr=%q err=%v", serr, err)
	}
}

func TestHistoryAndSearchWarnWhenNExceedsLimit(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	for _, args := range [][]string{
		{"history", "--room", "team", "-n", "501"},
		{"history", "-n", "600", "anything"},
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

func TestInstallJSONPreservesReportOnPartialFailure(t *testing.T) {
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
	runErr := runInstall(c, "install", []string{"claude", "--json"}, func(string, harness.Options) (string, error) {
		return "register MCP server: claude mcp add a2p2", errors.New("hook write failed")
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
	if runErr == nil || !strings.Contains(runErr.Error(), "hook write failed") {
		t.Fatalf("expected failing error preserved, got %v", runErr)
	}
	var got installReport
	if err := json.Unmarshal([]byte(buf.String()), &got); err != nil {
		t.Fatalf("expected structured json on partial failure, got %q: %v", buf.String(), err)
	}
	if got.Action != "install" || got.Harness != "claude" || !strings.Contains(got.Report, "register MCP server") {
		t.Fatalf("unexpected partial-failure json: %+v", got)
	}
}

func TestReplyClientRefRetryDoesNotAckNewerVersion(t *testing.T) {
	t.Parallel()
	var dropSendOnce atomic.Bool
	d := newDaemonForCLIWith(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == localapi.Prefix+"send" && dropSendOnce.Swap(false) {
				next.ServeHTTP(discardResponseWriter{header: make(http.Header)}, r)
				http.Error(w, `{"error":"connection lost","code":"internal"}`, http.StatusInternalServerError)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	if _, err := d.s.Register(t.Context(), "test", "bob", "/w/bob"); err != nil {
		t.Fatal(err)
	}

	out1, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "--to", "bob", "task one")
	if err != nil {
		t.Fatal(err)
	}
	id1 := strings.TrimSpace(out1)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, false, "", "reply", "--as", "bob", "--client-ref", "k-once", id1, "done one"); err != nil {
		t.Fatal(err)
	}
	if _, serr, err := d.run(t, false, "", "reply", "--as", "bob", "--client-ref", "k-once", id1, "done one"); err != nil || !strings.Contains(serr, "already sent") {
		t.Fatalf("idempotent retry: serr=%q err=%v", serr, err)
	}
	trOut1, _, err := d.run(t, false, "", "trace", id1, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var tr1 localapi.TraceResp
	if err := json.Unmarshal([]byte(trOut1), &tr1); err != nil {
		t.Fatal(err)
	}
	if len(tr1.Handled) != 1 {
		t.Fatalf("expected exactly 1 handled report after retry, got %+v", tr1.Handled)
	}

	out2, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "--to", "bob", "task v1")
	if err != nil {
		t.Fatal(err)
	}
	id2 := strings.TrimSpace(out2)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team"); err != nil {
		t.Fatal(err)
	}
	dropSendOnce.Store(true)
	if _, _, err := d.run(t, false, "", "reply", "--as", "bob", "--client-ref", "k-edit", id2, "answering v1"); err == nil {
		t.Fatal("expected first attempt to fail after committed send")
	}
	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "--replaces", id2, "task v2 changed"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team"); err != nil {
		t.Fatal(err)
	}
	jout, _, err := d.run(t, false, "", "reply", "--as", "bob", "--client-ref", "k-edit", "--json", id2, "answering v1")
	if err != nil {
		t.Fatalf("retry after edit: %v", err)
	}
	var resp replyResp
	if err := json.Unmarshal([]byte(jout), &resp); err != nil {
		t.Fatalf("retry json %q: %v", jout, err)
	}
	if !resp.Already || resp.Handled != "" || !strings.Contains(resp.HandledReport, "a2p2 ack --as bob ") {
		t.Fatalf("expected Already retry to skip ack and point to ack --as bob, got %+v", resp)
	}
	trOut2, _, err := d.run(t, false, "", "trace", id2, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var tr2 localapi.TraceResp
	if err := json.Unmarshal([]byte(trOut2), &tr2); err != nil {
		t.Fatal(err)
	}
	if len(tr2.Handled) != 0 {
		t.Fatalf("keyed retry wrongly marked edited v2 handled: %+v", tr2.Handled)
	}
	histOut, _, err := d.run(t, false, "", "history", "--room", "team", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var hist localapi.Entries
	if err := json.Unmarshal([]byte(histOut), &hist); err != nil {
		t.Fatal(err)
	}
	replies := 0
	for _, e := range hist.Entries {
		if e.Text == "answering v1" {
			replies++
		}
	}
	if replies != 1 {
		t.Fatalf("expected exactly 1 reply after retry, got %d", replies)
	}
}

type discardResponseWriter struct{ header http.Header }

func (d discardResponseWriter) Header() http.Header         { return d.header }
func (d discardResponseWriter) Write(p []byte) (int, error) { return len(p), nil }
func (d discardResponseWriter) WriteHeader(int)             {}

func TestReplyWithFilePendingApprovalAndDeclined(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	if _, err := d.s.Register(t.Context(), "test", "bob", "/w/bob"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, true, "yes\n", "room", "files", "team", "ask"); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "--to", "bob", "send report")
	if err != nil {
		t.Fatal(err)
	}
	origID := strings.TrimSpace(out)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team"); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(f, []byte("clean report\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	sout, serr, err := d.run(t, false, "", "reply", "--as", "bob", "--file", f, origID, "here is the report")
	if err != nil {
		t.Fatalf("file reply text: %v", err)
	}
	if !strings.Contains(sout, "a2p2 confirm ") || !strings.Contains(serr, "a2p2 ack --as bob "+origID) {
		t.Fatalf("pending file reply missing confirm/ack guidance: out=%q serr=%q", sout, serr)
	}

	jout, _, err := d.run(t, false, "", "reply", "--as", "bob", "--file", f, "--json", origID, "here is the report json")
	if err != nil {
		t.Fatalf("file reply json: %v", err)
	}
	var pending replyFilesResp
	if err := json.Unmarshal([]byte(jout), &pending); err != nil {
		t.Fatalf("pending json %q: %v", jout, err)
	}
	if pending.State == node.RequestSent || pending.Handled != "" || !strings.Contains(pending.HandledReport, "a2p2 ack --as bob "+origID) {
		t.Fatalf("pending file reply json missing ack hint: %+v", pending)
	}

	dDecline := newDaemonForCLIWith(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == localapi.Prefix+"send" {
				_ = json.NewEncoder(w).Encode(localapi.SendFilesResp{Request: "q_dec", State: node.RequestDeclined})
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	djout, _, err := dDecline.run(t, false, "", "reply", "--as", "bob", "--file", f, "--json", origID, "declined file")
	if err != nil {
		t.Fatalf("declined file reply: %v", err)
	}
	var declined replyFilesResp
	if err := json.Unmarshal([]byte(djout), &declined); err != nil {
		t.Fatal(err)
	}
	if declined.State != node.RequestDeclined || declined.Handled != "" || !strings.Contains(declined.HandledReport, "declined") {
		t.Fatalf("declined file reply json: %+v", declined)
	}
}

func TestReplyAckUncertainReportsUnknownWithAsFlag(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLIWith(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == localapi.Prefix+"ack" {
				http.Error(w, `{"error":"broken pipe","code":"internal"}`, http.StatusInternalServerError)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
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

	_, serr, err := d.run(t, false, "", "reply", "--as", "bob", origID, "pong")
	if err != nil {
		t.Fatalf("reply text on ack failure: %v", err)
	}
	if !strings.Contains(serr, "unknown") || strings.Contains(serr, "not sent") || !strings.Contains(serr, "a2p2 ack --as bob "+origID) {
		t.Fatalf("expected unknown + --as bob in stderr, got %q", serr)
	}

	jout, _, err := d.run(t, false, "", "reply", "--as", "bob", "--json", origID, "pong json")
	if err != nil {
		t.Fatalf("reply json on ack failure: %v", err)
	}
	var resp replyResp
	if err := json.Unmarshal([]byte(jout), &resp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.HandledReport, "unknown") || strings.Contains(resp.HandledReport, "not sent") || !strings.Contains(resp.HandledReport, "a2p2 ack --as bob "+origID) {
		t.Fatalf("expected unknown + --as bob in json, got %+v", resp)
	}
}

func TestReplyMatchesSendOnOverLimitAndRecipientWarnings(t *testing.T) {
	d := newDaemonForCLI(t)
	if _, err := d.s.Register(t.Context(), "test", "bob", "/w/bob"); err != nil {
		t.Fatal(err)
	}
	out, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "--to", "bob", "task")
	if err != nil {
		t.Fatal(err)
	}
	origID := strings.TrimSpace(out)
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team"); err != nil {
		t.Fatal(err)
	}

	tooLong := strings.Repeat("x", 16385)
	if _, _, err := d.run(t, false, "", "reply", "--as", "bob", origID, tooLong); exitCode(err) != exitTooLong {
		t.Fatalf("over-limit arg reply: exit %d for %v", exitCode(err), err)
	}
	var sendCalled atomic.Bool
	dNoSend := newDaemonForCLIWith(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == localapi.Prefix+"send" {
				sendCalled.Store(true)
			}
			next.ServeHTTP(w, r)
		})
	})
	quotes := strings.Repeat(`"`, 8192)
	if _, _, err := dNoSend.run(t, false, "", "reply", "--as", "bob", origID, quotes); exitCode(err) != exitTooLong || !strings.Contains(err.Error(), "once encoded") {
		t.Fatalf("encoded-overflow reply: exit %d for %v", exitCode(err), err)
	}
	if sendCalled.Load() {
		t.Fatal("encoded-overflow reply contacted /v2/send")
	}
	stdinFile := filepath.Join(t.TempDir(), "stdin.txt")
	if err := os.WriteFile(stdinFile, []byte(tooLong), 0o600); err != nil {
		t.Fatal(err)
	}
	fIn, err := os.Open(stdinFile)
	if err != nil {
		t.Fatal(err)
	}
	oldStdin := os.Stdin
	os.Stdin = fIn
	t.Cleanup(func() { os.Stdin = oldStdin; fIn.Close() })
	_, _, err = d.run(t, false, "", "reply", "--as", "bob", origID)
	os.Stdin = oldStdin
	fIn.Close()
	if exitCode(err) != exitTooLong {
		t.Fatalf("over-limit stdin reply: exit %d for %v", exitCode(err), err)
	}

	ghostLocal := "ghost@" + d.s.MachineID()
	_, serr, err := d.run(t, false, "", "reply", "--as", "bob", "--to", ghostLocal, origID, "hi ghost")
	if err != nil {
		t.Fatalf("reply to unregistered local label: %v", err)
	}
	if !strings.Contains(serr, "warning: held for ghost@"+d.s.MachineID()[:8]) {
		t.Fatalf("expected warning prefix for unregistered recipient, got %q", serr)
	}

	att := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(att, []byte("payload\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dFileResp := newDaemonForCLIWith(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == localapi.Prefix+"send" {
				var req localapi.SendReq
				_ = json.NewDecoder(r.Body).Decode(&req)
				state := node.RequestSent
				if strings.Contains(req.Text, "pending") {
					state = "waiting"
				}
				_ = json.NewEncoder(w).Encode(localapi.SendFilesResp{
					Request:       "q_file",
					State:         state,
					Message:       "abcdef0123456789",
					To:            []string{"ghost@11223344"},
					NotRegistered: []string{"ghost@11223344"},
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	_, fserrSent, err := dFileResp.run(t, false, "", "reply", "--as", "bob", "--to", "ghost@11223344", "--file", att, origID, "sent attachment")
	if err != nil {
		t.Fatalf("sent file reply with unregistered recipient: %v", err)
	}
	if !strings.Contains(fserrSent, "warning: held for ghost@11223344") {
		t.Fatalf("expected warning prefix on sent file reply, got %q", fserrSent)
	}
	_, fserrPending, err := dFileResp.run(t, false, "", "reply", "--as", "bob", "--to", "ghost@11223344", "--file", att, origID, "pending attachment")
	if err != nil {
		t.Fatalf("pending file reply with unregistered recipient: %v", err)
	}
	if strings.Contains(fserrPending, "warning: held for") {
		t.Fatalf("pending file reply should not print held warning before approval, got %q", fserrPending)
	}

	dNotSeen := newDaemonForCLIWith(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == localapi.Prefix+"send" {
				_ = json.NewEncoder(w).Encode(localapi.SendResp{
					ID:      "abcdef0123456789",
					To:      []string{"ghost@11223344"},
					NotSeen: []string{"ghost@11223344"},
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	_, nserr, err := dNotSeen.run(t, false, "", "reply", "--as", "bob", "--to", "ghost@11223344", origID, "hi remote ghost")
	if err != nil {
		t.Fatalf("reply with not_seen: %v", err)
	}
	if !strings.Contains(nserr, "warning:") || !strings.Contains(nserr, "ghost@11223344") {
		t.Fatalf("expected not_seen warning on reply stderr, got %q", nserr)
	}
}

func TestAReplyToAPlainPostSaysNothingAboutAHandledReport(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	post, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "a plain post")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team"); err != nil {
		t.Fatal(err)
	}
	_, serr, err := d.run(t, false, "", "reply", "--as", "bob", strings.TrimSpace(post), "noted")
	if err != nil || strings.Contains(serr, "handled") {
		t.Fatalf("reply: %v, stderr %q", err, serr)
	}
}

func TestARepeatedReplyAlsoReportsTheOriginalHandled(t *testing.T) {
	t.Parallel()
	var failAck atomic.Bool
	d := newDaemonForCLIWith(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == localapi.Prefix+"ack" && failAck.Swap(false) {
				http.Error(w, `{"error":"connection lost","code":"internal"}`, http.StatusInternalServerError)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	if _, err := d.s.Register(t.Context(), "test", "bob", "/w/bob"); err != nil {
		t.Fatal(err)
	}
	task, _, err := d.run(t, false, "", "send", "--as", "alice", "--room", "team", "--to", "bob", "task")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, false, "", "inbox", "--as", "bob", "--room", "team"); err != nil {
		t.Fatal(err)
	}
	args := []string{"--as", "bob", "--client-ref", "k", strings.TrimSpace(task), "done"}
	failAck.Store(true)
	if _, _, err := d.run(t, false, "", "reply", args...); err != nil {
		t.Fatal(err)
	}
	_, serr, err := d.run(t, false, "", "reply", args...)
	if err != nil || !strings.Contains(serr, "already sent") || !strings.Contains(serr, "handled, report ") {
		t.Fatalf("repeat: %v, stderr %q", err, serr)
	}
	_, serr, err = d.run(t, false, "", "reply", args...)
	if err != nil || !strings.Contains(serr, "already reported handled") {
		t.Fatalf("second repeat: %v, stderr %q", err, serr)
	}
}
