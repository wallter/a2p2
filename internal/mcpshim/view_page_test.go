package mcpshim

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestViewBudgetPagesWholeMessagesInBothDirections(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"recent", "skipped", "thread"} {
		t.Run(mode, func(t *testing.T) {
			c := startDaemon(t)
			a := connect(t, c, "alice")
			agentID(t, a)
			bob := newWriter(t, c, "bob")
			args := map[string]any{"max_bytes": 1300}
			if mode == "skipped" {
				ok(t, a, "inbox", map[string]any{"level": "none", "peek": true})
				args["skipped"] = true
			}
			var ids []string
			for i := range 7 {
				req := localapi.SendReq{Text: strings.Repeat("🍊<&\"\u200b", 30), AskHandled: true}
				if mode == "thread" && i > 0 {
					req.ReplyTo = ids[0]
					req.AskHandled = false
					req.To = []string{agentID(t, a)}
				}
				ids = append(ids, bob.send(req))
			}
			omitted := ids[0]
			if mode == "thread" {
				args["thread"] = ids[0]
				omitted = ids[len(ids)-1]
			} else if mode == "recent" {
				args["recent"] = 50
			}
			for _, budget := range []int{-1, 511, 512} {
				args["max_bytes"] = budget
				want := node.ErrorInvalid
				if budget == 512 {
					want = node.ErrorTooLarge
				}
				if r := refusal(t, a, "inbox", args); r.Code != want {
					t.Fatalf("budget %d: %+v", budget, r)
				}
			}
			args["max_bytes"] = 1300
			var got []string
			for range len(ids) + 1 {
				p, text := readPage(t, a, args)
				if len(p.Messages) == 0 || p.Seen != "" || p.More != 0 {
					t.Fatalf("bad view: %s", text)
				}
				if len(got) == 0 {
					if r := refusal(t, a, "ack", map[string]any{"id": omitted}); r.Code != node.ErrorNotShown {
						t.Fatalf("omitted message: %+v", r)
					}
				}
				var part []string
				for _, m := range p.Messages {
					if m.TextCut != "" || strings.Count(m.Text, "🍊") != 30 {
						t.Fatalf("partial message: %s", text)
					}
					part = append(part, m.ID)
				}
				if mode == "thread" {
					got = append(got, part...)
					args["after"] = part[len(part)-1]
				} else {
					got = append(part, got...)
					args["before"] = part[0]
				}
				if !strings.Contains(text, `"note":`) {
					break
				}
			}
			if !slices.Equal(got, ids) {
				t.Fatalf("got %v want %v", got, ids)
			}
			delete(args, "after")
			delete(args, "before")
			args["max_bytes"] = 0
			_, full := readPage(t, a, args)
			for _, budget := range []int{40000, len(full)} {
				args["max_bytes"] = budget
				if _, page := readPage(t, a, args); page != full {
					t.Fatalf("budget %d changed the complete view", budget)
				}
			}
			args["max_bytes"] = len(full) - 1
			p, _ := readPage(t, a, args)
			// A thread leaves out of its middle, history its oldest.
			if mode == "thread" {
				omitted = ids[1]
			}
			if (mode == "thread" && (p.Messages[0].ID != ids[0] || p.Messages[len(p.Messages)-1].ID != ids[len(ids)-1])) ||
				len(p.Messages) >= len(ids) || slices.ContainsFunc(pageIDs(p), func(id string) bool { return id == omitted }) {
				t.Fatalf("wrong boundary for %s: %+v", mode, p.Messages)
			}
			ok(t, a, "ack", map[string]any{"id": omitted})
		})
	}
}

func TestViewBudgetKeepsUnreadAndRefusesAnOversizeMessage(t *testing.T) {
	c := startDaemon(t)
	a := claudeSession(t, c, "alice", "2000")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	id := bob.send(localapi.SendReq{Text: strings.Repeat("x", 1600), AskHandled: true})
	if r := refusal(t, a, "inbox", map[string]any{"recent": 1, "max_bytes": 32000}); r.Code != node.ErrorTooLarge {
		t.Fatalf("inline cap: %+v", r)
	}
	if r := refusal(t, a, "ack", map[string]any{"id": id}); r.Code != node.ErrorNotShown {
		t.Fatal(r)
	}
	for range 10 {
		bob.send(localapi.SendReq{Text: "new"})
	}
	text := ok(t, a, "inbox", map[string]any{"peek": true, "max_bytes": 512})
	var peek peekOut
	if len(text) > 512 || json.Unmarshal([]byte(text), &peek) != nil || peek.Unread != 11 || peek.FirstOmitted == 0 {
		t.Fatal(text)
	}
	p, text := readPage(t, a, map[string]any{"recent": 1, "max_bytes": 18000})
	if len(text) > 1000 || len(p.Messages) != 1 || p.Seen != "" || unread(t, a) != 11 {
		t.Fatal(text)
	}
}

func TestOlderDaemonCannotSilentlyIgnoreViewBudget(t *testing.T) {
	t.Parallel()
	_, home := startDaemonHome(t)

	c := proxy(t, daemon.SockPath(home), func(path string, body []byte) []byte {
		if path == localapi.Prefix+"history" || path == localapi.Prefix+"thread" {
			t.Errorf("retried without the budget on %s", path)
		}
		return body
	}, func(path string, status int, body []byte) (int, []byte) {
		if path == localapi.Prefix+"view_page" {
			return 404, []byte(`{"error":"no such local API call","code":"invalid_request"}`)
		}
		return status, body
	})
	a := connect(t, c, "reader")
	for _, args := range []map[string]any{{"recent": 1}, {"skipped": true}, {"thread": "0123456789ab"}} {
		args["max_bytes"] = 512
		if r := refusal(t, a, "inbox", args); r.Code != node.ErrorVersion || !strings.Contains(r.Error, "a2p2 stop") {
			t.Fatal(r)
		}
	}
}

func TestEmptyViewAndRefusedPeekKeepLabelAvailable(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connectUnpinned(t, c, "agy", "/work/empty")
	aid := agentID(t, a)
	p, _ := readPage(t, a, map[string]any{"recent": 1, "max_bytes": 512})
	if len(p.Messages) != 0 || p.Seen != "" {
		t.Fatal(p)
	}
	bob := newWriter(t, c, "bob")
	for _, room := range []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel"} {
		createRoom(t, c, room)
		bob.send(localapi.SendReq{Room: room, Text: "update", To: []string{aid}})
	}
	if r := refusal(t, a, "inbox", map[string]any{"peek": true, "max_bytes": 512}); r.Code != node.ErrorTooLarge {
		t.Fatal(r)
	}
	ok(t, a, "whoami", map[string]any{"name": "ready-reader"})
}

func TestRecentCountAndByteBoundaries(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	var ids []string
	for range 52 {
		ids = append(ids, bob.send(localapi.SendReq{Text: "a < b & c"}))
	}
	p, full := readPage(t, a, map[string]any{"recent": 1000, "max_bytes": 32000})
	if len(p.Messages) != 50 || p.Messages[0].ID != ids[2] || p.Messages[49].ID != ids[51] {
		t.Fatal(full)
	}
	if _, exact := readPage(t, a, map[string]any{"recent": 50, "max_bytes": len(full)}); exact != full {
		t.Fatalf("the whole page no longer fits in %d bytes", len(full))
	}
	p, short := readPage(t, a, map[string]any{"recent": 50, "max_bytes": len(full) - 1})
	if len(p.Messages) != 49 || p.Messages[0].ID != ids[3] || p.Messages[48].ID != ids[51] || !strings.Contains(short, "before") {
		t.Fatal(short)
	}
}
