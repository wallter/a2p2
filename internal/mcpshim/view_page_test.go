package mcpshim

import (
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestViewBudgetPagesWholeMessagesInBothDirections(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"recent", "skipped"} {
		t.Run(mode, func(t *testing.T) {
			c := startDaemon(t)
			a := connect(t, c, "alice")
			alice := agentID(t, a)
			bob := newWriter(t, c, "bob")
			args := map[string]any{"page": 1300}
			if mode == "skipped" {
				ok(t, a, "whoami", map[string]any{"level": "none"})
				args["skipped"] = true
			}
			var ids []string
			for range 7 {
				req := localapi.SendReq{Text: strings.Repeat("🍊<&\"\u200b", 30), To: []string{alice}}
				ids = append(ids, bob.send(req))
			}
			omitted := ids[0]
			if mode == "recent" {
				args["recent"] = 50
			}
			args["page"] = 2600
			var got []string
			for range len(ids) + 1 {
				p, text := readPage(t, a, args)
				if len(p.Messages) == 0 || p.More != 0 {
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
				got = append(part, got...)
				args["before"] = part[0]
				if !strings.Contains(text, `"note":`) {
					break
				}
			}
			if !slices.Equal(got, ids) {
				t.Fatalf("got %v want %v", got, ids)
			}
			delete(args, "before")
			args["page"] = node.DefaultInboxBytes
			_, full := readPage(t, a, args)
			for _, budget := range []int{node.MaxInboxBytes, len(full)} {
				args["page"] = budget
				if _, page := readPage(t, a, args); page != full {
					t.Fatalf("budget %d changed the complete view", budget)
				}
			}
			args["page"] = len(full) - 1
			p, _ := readPage(t, a, args)
			// History leaves out its oldest.
			if len(p.Messages) >= len(ids) || slices.ContainsFunc(pageIDs(p), func(id string) bool { return id == omitted }) {
				t.Fatalf("wrong boundary for %s: %+v", mode, p.Messages)
			}
			ok(t, a, "ack", map[string]any{"id": omitted})
		})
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
		args["page"] = 512
		if r := refusal(t, a, "inbox", args); r.Code != node.ErrorVersion || !strings.Contains(r.Error, "a2p2 stop") {
			t.Fatal(r)
		}
	}
}

func TestAnEmptyViewKeepsTheLabelAvailable(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connectUnpinned(t, c, "agy", "/work/empty")
	aid := agentID(t, a)
	p, _ := readPage(t, a, map[string]any{"recent": 1})
	if len(p.Messages) != 0 {
		t.Fatal(p)
	}
	bob := newWriter(t, c, "bob")
	for _, room := range []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel"} {
		createRoom(t, c, room)
		bob.send(localapi.SendReq{Room: room, Text: "update", To: []string{aid}})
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
	p, full := readPage(t, a, map[string]any{"recent": 1000, "page": 32000})
	if len(p.Messages) != 50 || p.Messages[0].ID != ids[2] || p.Messages[49].ID != ids[51] {
		t.Fatal(full)
	}
	if _, exact := readPage(t, a, map[string]any{"recent": 50, "page": len(full)}); exact != full {
		t.Fatalf("the whole page no longer fits in %d bytes", len(full))
	}
	p, short := readPage(t, a, map[string]any{"recent": 50, "page": len(full) - 1})
	if len(p.Messages) != 49 || p.Messages[0].ID != ids[3] || p.Messages[48].ID != ids[51] || !strings.Contains(short, "before") {
		t.Fatal(short)
	}
}
