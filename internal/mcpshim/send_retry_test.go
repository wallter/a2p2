package mcpshim

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// The real daemon commits the write, then the socket proxy truncates
// the response. Count deliveries independently of the sender's result.
func TestMCPDroppedSendResponseDoesNotPostTwice(t *testing.T) {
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
				if path == "/v2/send" && sends.Add(1) <= tc.lost && status == 200 {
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
			// Identical input on a new tool invocation is an intentional send.
			if idOf(t, ok(t, a, "send", args)) == page[0].ID {
				t.Fatal("new invocation reused the old message")
			}
		})
	}
}

// D123: every text-writing tool uses one key per invocation. A replay
// returns the original record even for actions with follow-up effects.
func TestMCPRepliesQuestionsAndEditsRecoverTheOriginalWrite(t *testing.T) {
	c, home := startDaemonHome(t)
	var calls atomic.Int32
	recovered := make(chan localapi.SendResp, 8)
	p := proxy(t, daemon.SockPath(home), func(_ string, b []byte) []byte { return b },
		func(path string, status int, b []byte) (int, []byte) {
			if path == "/v2/send" && status == 200 {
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
	if !strings.HasPrefix(parse(t, reply).HandledReport, "sent:") {
		t.Fatal(reply)
	}
	write("ask_human", map[string]any{"question": "Publish now?"})
	id := idOf(t, reply)
	write("send", map[string]any{"replaces": id, "text": "revised"})
	write("send", map[string]any{"replaces": id, "text": ""})
}

func TestMCPFailedDialIsNotAnUncertainSend(t *testing.T) {
	sh := &shim{c: localapi.NewClient(daemon.SockPath(t.TempDir())), harness: "codex", id: "alice"}
	_, err := post[localapi.SendFilesResp](t.Context(), sh, localapi.SendReq{Files: []string{"file"}})
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "dial" {
		t.Fatalf("want original dial failure, got %v", err)
	}
}
