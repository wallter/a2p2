package mcpshim

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

var noteCall = regexp.MustCompile(`inbox (\{[^}]*\})`)

// nextCall is the inbox call a view's note gives, or nil when it gives none.
func nextCall(t *testing.T, note string) map[string]any {
	t.Helper()
	m := noteCall.FindStringSubmatch(note)
	if m == nil {
		return nil
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(m[1]), &raw); err != nil {
		t.Fatalf("note %q: %v", note, err)
	}
	if n, ok := raw["max_bytes"].(float64); ok {
		raw["max_bytes"] = int(n)
	}
	return raw
}

func pageIDs(p page) []string {
	var out []string
	for _, m := range p.Messages {
		out = append(out, m.ID)
	}
	return out
}

// walkThread reads a thread view and then every call its notes give, and puts
// the messages in the order they belong: the first page is the first message and
// the newest ones, and the calls read what lies between.
func walkThread(t *testing.T, cs *mcp.ClientSession, args map[string]any) (all []string, first page) {
	t.Helper()
	first, text := readPage(t, cs, args)
	call := nextCall(t, first.Note)
	if call == nil {
		if first.Note != "" {
			t.Fatalf("a note that gives no call: %s", text)
		}
		return pageIDs(first), first
	}
	at := slices.Index(pageIDs(first), call["after"].(string))
	if at != 0 {
		t.Fatalf("the middle does not start after the first message: %s", text)
	}
	var middle []string
	for range 100 {
		p, text := readPage(t, cs, call)
		if len(p.Messages) == 0 {
			t.Fatalf("an empty middle page: %s", text)
		}
		middle = append(middle, pageIDs(p)...)
		next := nextCall(t, p.Note)
		// Without room for a newest message the view goes on forward, as
		// after always has.
		if next == nil && strings.HasPrefix(p.Note, "For later messages") {
			next = maps.Clone(call)
			next["after"] = middle[len(middle)-1]
		}
		if call = next; call == nil {
			head := pageIDs(first)
			all = append(all, head[0])
			all = append(all, middle...)
			return append(all, head[1:]...), first
		}
	}
	t.Fatal("the calls never end")
	return nil, first
}

func longThread(t *testing.T, c *localapi.Client, n, size int, to string) []string {
	t.Helper()
	bob := newWriter(t, c, "bob")
	var ids []string
	for i := range n {
		req := localapi.SendReq{Text: fmt.Sprintf("m%03d %s", i, strings.Repeat("x", size))}
		if i == 0 {
			req.AskHandled = true
		} else {
			req.ReplyTo, req.To = ids[0], []string{to}
		}
		ids = append(ids, bob.send(req))
	}
	return ids
}

func TestAThreadViewShowsItsFirstMessageAndTheNewestAndSaysHowToReadTheRest(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	ids := longThread(t, c, 61, 2000, agentID(t, a))

	before := unread(t, a)
	all, first := walkThread(t, a, map[string]any{"thread": ids[0]})
	got := pageIDs(first)
	if got[0] != ids[0] || got[len(got)-1] != ids[60] || len(got) < 3 {
		t.Fatalf("first view %v", got)
	}
	left := 61 - len(got)
	if !strings.HasPrefix(first.Note, fmt.Sprintf("%d messages left out ", left)) {
		t.Fatalf("note %q, want %d left out", first.Note, left)
	}
	if !slices.Equal(all, ids) {
		t.Fatalf("following the notes gave %d messages: %v", len(all), all)
	}
	if first.Seen != "" || before == 0 || unread(t, a) != before {
		t.Fatalf("a thread view marked something: seen %q unread %d", first.Seen, unread(t, a))
	}
}

func TestAThreadViewWithAByteBudgetGivesCallsThatKeepIt(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	ids := longThread(t, c, 12, 300, agentID(t, a))
	for _, budget := range []int{1000, 1500, 3000} {
		all, first := walkThread(t, a, map[string]any{"thread": ids[0], "max_bytes": budget})
		if call := nextCall(t, first.Note); call != nil && call["before"] != nil && call["max_bytes"] != budget {
			t.Fatalf("budget %d: the call dropped it: %q", budget, first.Note)
		}
		if !slices.Equal(all, ids) {
			t.Fatalf("budget %d: %v", budget, all)
		}
	}
}

func TestOmittedThreadMessagesCannotBeReportedUntilRead(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	ids := longThread(t, c, 30, 1000, agentID(t, a))
	p, _ := readPage(t, a, map[string]any{"thread": ids[0]})
	if slices.Contains(pageIDs(p), ids[1]) {
		t.Fatal("the second message was not left out")
	}
	if r := refusal(t, a, "ack", map[string]any{"id": ids[1]}); r.Code != node.ErrorNotShown {
		t.Fatalf("omitted message: %+v", r)
	}
}

func TestAfterAloneStillReadsEverythingAfterIt(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	ids := longThread(t, c, 30, 1500, agentID(t, a))
	var p page
	if err := json.Unmarshal([]byte(ok(t, a, "inbox", map[string]any{"thread": ids[0], "after": ids[0]})), &p); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pageIDs(p), ids[1:]) || p.Note != "" {
		t.Fatalf("after alone gave %d messages, note %q", len(p.Messages), p.Note)
	}
}

func TestADefaultViewGivesAMessageTooLargeForItWhole(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	aid := agentID(t, a)
	bob := newWriter(t, c, "bob")
	// Control characters print as six bytes each, past any default page.
	big := strings.Repeat("\u200b", 5000)
	root := bob.send(localapi.SendReq{Text: big, AskHandled: true})
	reply := bob.send(localapi.SendReq{Text: big, ReplyTo: root, To: []string{aid}})
	for _, args := range []map[string]any{{"thread": root}, {"recent": 1}} {
		var p page
		s := ok(t, a, "inbox", args)
		if err := json.Unmarshal([]byte(s), &p); err != nil || len(p.Messages) == 0 || p.Messages[len(p.Messages)-1].ID != reply {
			t.Fatalf("%v: %.200s", args, s)
		}
		if len(s) <= node.DefaultInboxBytes {
			t.Fatalf("%v: the fixture is not over the default budget", args)
		}
	}
}

func TestDefaultRecentAndSkippedViewsAreBounded(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"recent", "skipped"} {
		t.Run(mode, func(t *testing.T) {
			c := startDaemon(t)
			a := connect(t, c, "alice")
			aid := agentID(t, a)
			args := map[string]any{"recent": 50}
			if mode == "skipped" {
				ok(t, a, "inbox", map[string]any{"level": "none", "peek": true})
				args = map[string]any{"skipped": true, "recent": 50}
			}
			ids := longThread(t, c, 40, 2000, aid)
			p, _ := readPage(t, a, args)
			if len(p.Messages) == 0 || p.Messages[len(p.Messages)-1].ID != ids[39] || !strings.Contains(p.Note, "before") {
				t.Fatalf("%s: %d messages, note %q", mode, len(p.Messages), p.Note)
			}
		})
	}
}

func TestAViewWithSeenOrLevelConfirmsFirstAndKeepsTheDefaultBound(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	aid := agentID(t, a)
	ids := longThread(t, c, 30, 1500, aid)
	// The test client returns the page's seen token by itself unless a call
	// gives one.
	held, _ := readPage(t, a, map[string]any{"seen": ""})
	p, _ := readPage(t, a, map[string]any{"thread": ids[0], "seen": held.Seen})
	if len(held.Messages) == 0 || p.Confirmed != len(held.Messages) || nextCall(t, p.Note) == nil {
		t.Fatalf("confirmed %d of %d, note %q", p.Confirmed, len(held.Messages), p.Note)
	}
	p, _ = readPage(t, a, map[string]any{"recent": 50, "level": "all"})
	if len(p.Levels) == 0 || p.Note == "" {
		t.Fatalf("levels %v note %q", p.Levels, p.Note)
	}
}

func TestAThreadViewReadsOverWithdrawnEdgesAndBranches(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	aid := agentID(t, a)
	ids := longThread(t, c, 20, 700, aid)
	bob := newWriter(t, c, "bob")
	// The thread's first message and one in the middle are withdrawn: both are
	// still places the calls can start and end at.
	for _, id := range []string{ids[0], ids[10]} {
		bob.send(localapi.SendReq{Replaces: id})
	}
	// What the whole thread holds, as a read without a budget lists it.
	whole := func(id string) []string {
		var es localapi.Entries
		if err := c.Call(t.Context(), "thread", localapi.ThreadReq{Agent: aid, ID: id}, &es); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range es.Entries {
			out = append(out, node.ShortID(e.ID))
		}
		return out
	}
	root := ids[0]
	ids = whole(root)
	all, _ := walkThread(t, a, map[string]any{"thread": root, "max_bytes": 1500})
	if len(ids) < 10 || !slices.Equal(all, ids) {
		t.Fatalf("got %d of %d: %v", len(all), len(ids), all)
	}
	// Under a reply the view is that reply and what was posted under it.
	under := []string{ids[1]}
	for range 6 {
		under = append(under, bob.send(localapi.SendReq{Text: strings.Repeat("y", 700), ReplyTo: under[len(under)-1], To: []string{aid}}))
	}
	under = whole(ids[1])
	all, _ = walkThread(t, a, map[string]any{"thread": ids[1], "max_bytes": 1500})
	if !slices.Equal(all, under) {
		t.Fatalf("branch: got %v want %v", all, under)
	}
}
