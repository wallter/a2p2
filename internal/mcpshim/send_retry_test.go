package mcpshim

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestMCPDroppedSendResponseDoesNotPostTwice(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name            string
		files, approval bool
		lost            int32
	}{
		{"direct", false, false, 1},
		{"both responses lost", false, false, 2},
		{"file", true, false, 1},
		{"file waiting for approval", true, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, home := startDaemonHome(t)
			if tc.approval {
				askFirst(t, c, "local")
			}
			var sends atomic.Int32
			p := proxy(t, daemon.SockPath(home), func(_ string, b []byte) []byte { return b }, func(path string, status int, b []byte) (int, []byte) {
				if path == localapi.Prefix+"send" && sends.Add(1) <= tc.lost && status == 200 {
					return status, []byte(`{"id":`)
				}
				return status, b
			})
			a, b := connect(t, p, "alice"), connect(t, c, "bob")
			args := map[string]any{"text": "private note", "to": []string{agentID(t, b)}}
			if tc.files {
				file := filepath.Join(t.TempDir(), "project.txt")
				if err := os.WriteFile(file, []byte("results"), 0600); err != nil {
					t.Fatal(err)
				}
				args["files"] = []string{file}
			}
			out, failed := call(t, a, "send", args)
			page := parseEntries(t, ok(t, b, "inbox", nil))
			if tc.approval {
				var qs localapi.RequestsResp
				if err := c.Call(t.Context(), "requests", localapi.Empty{}, &qs); err != nil || len(qs.Requests) != 1 || len(page) != 0 {
					t.Errorf("pending requests %d, messages %d: %v", len(qs.Requests), len(page), err)
				}
			} else if len(page) != 1 || page[0].Text != "private note" {
				t.Errorf("received %d messages, want one", len(page))
			}
			if tc.files || tc.lost == 2 {
				var r localapi.Refusal
				if !failed || json.Unmarshal([]byte(out), &r) != nil || r.Code != "send_uncertain" || r.Retryable || strings.Contains(out, "private note") || strings.Contains(out, "project.txt") {
					t.Errorf("want non-retryable uncertain outcome, got %s", out)
				}
				if sends.Load() != tc.lost {
					t.Errorf("send attempts %d", sends.Load())
				}
				return
			}
			if failed || len(page) != 1 || idOf(t, out) != page[0].ID || parse(t, out).RoomLabel != "local" || strings.Contains(out, "everyone") || sends.Load() != 2 {
				t.Fatalf("recovered send: %s", out)
			}

			if idOf(t, ok(t, a, "send", args)) == page[0].ID {
				t.Fatal("new invocation reused the old message")
			}
		})
	}
}

func TestMCPRepliesQuestionsAndEditsRecoverTheOriginalWrite(t *testing.T) {
	t.Parallel()
	c, home := startDaemonHome(t)
	var calls atomic.Int32
	recovered := make(chan localapi.SendResp, 8)
	p := proxy(t, daemon.SockPath(home), func(_ string, b []byte) []byte { return b },
		func(path string, status int, b []byte) (int, []byte) {
			if path == localapi.Prefix+"send" && status == 200 {
				var m localapi.SendResp
				if err := json.Unmarshal(b, &m); err != nil {
					t.Error(err)
				}
				recovered <- m
				if calls.Add(1)%2 == 1 {
					return status, []byte("{")
				}
			}
			return status, b
		})
	a, b := connect(t, p, "alice"), connect(t, c, "bob")
	parent := idOf(t, ok(t, b, "send", map[string]any{"text": "review?", "to": []string{agentID(t, a)}}))
	ok(t, a, "inbox", nil)
	write := func(tool string, args map[string]any) string {
		t.Helper()
		out := ok(t, a, tool, args)
		if len(recovered) != 2 {
			t.Fatalf("%s got %d successful attempts", tool, len(recovered))
		}
		first, retry := <-recovered, <-recovered
		if first.Already || !retry.Already || first.ID == "" || first.ID != retry.ID || idOf(t, out) != node.ShortID(first.Message) || strings.Contains(out, "everyone") {
			t.Fatalf("%s: %+v then %+v returned %s", tool, first, retry, out)
		}
		return out
	}
	reply := write("reply", map[string]any{"id": parent, "text": "ready"})
	if parse(t, reply).HandledReport != "" {
		t.Fatal(reply)
	}
	write("ask_human", map[string]any{"question": "Publish now?"})
	id := idOf(t, reply)
	write("send", map[string]any{"replaces": id, "text": "revised"})
	write("send", map[string]any{"replaces": id, "text": ""})
}

func TestMCPFailedDialIsNotAnUncertainSend(t *testing.T) {
	t.Parallel()
	sh := &shim{c: localapi.NewClient(daemon.SockPath(t.TempDir())), harness: "codex", id: "alice"}
	_, err := sh.post(t.Context(), localapi.SendReq{Files: []string{"file"}})
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "dial" {
		t.Fatalf("want original dial failure, got %v", err)
	}
}

func TestMCPRecoversWhenDaemonRestartsAfterCommitBeforeReply(t *testing.T) {
	t.Parallel()
	d := newTestDaemon(t, "testbox")
	reader := connect(t, d.c, "reader")
	to := agentID(t, reader)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	committed := make(chan string, 1)
	resume := make(chan struct{})
	var sends atomic.Int32
	p := proxy(t, daemon.SockPath(d.home), func(_ string, b []byte) []byte { return b }, func(path string, status int, b []byte) (int, []byte) {
		if path == localapi.Prefix+"send" && sends.Add(1) == 1 && status == 200 {
			committed <- string(b)
			select {
			case <-resume:
			case <-ctx.Done():
			}
			return status, []byte(`{"id":`)
		}
		return status, b
	})
	sh := newShim(p, "test", "writer", "/work/writer")
	type result struct {
		raw string
		err error
	}
	done := make(chan result, 1)
	go func() {
		defer close(done)
		raw, err := sh.send(ctx, sendIn{Text: "ready", To: []string{to}})
		done <- result{raw, err}
	}()
	t.Cleanup(func() {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("sender did not stop")
		}
	})
	var id string
	select {
	case raw := <-committed:
		id = node.ShortID(idOf(t, raw))
	case early := <-done:
		t.Fatalf("send finished before restart: %+v", early)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	d.restart()
	close(resume)
	select {
	case got := <-done:
		var replay sent
		if got.err != nil || json.Unmarshal([]byte(got.raw), &replay) != nil || !replay.Already || replay.ID != id || sends.Load() != 2 {
			t.Fatalf("recovery: %+v, want %s in two attempts, got %d", got, id, sends.Load())
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if page := parseEntries(t, ok(t, reader, "inbox", nil)); len(page) != 1 || page[0].ID != id {
		t.Fatalf("expected only %s after restart: %+v", id, page)
	}
}
