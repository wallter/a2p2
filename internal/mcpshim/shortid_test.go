package mcpshim

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// Through the tools: inbox shows 12-character ids, and a reply names the
// message it answers by its short id (parent) and first words (re), so an
// agent with several questions open can match each ruling to its
// question. reply and ack take the short id as shown.
func TestAnInboxReplyNamesTheMessageItAnswersByShortIDAndFirstWords(t *testing.T) {
	c := startDaemon(t)
	w := connect(t, c, "worker")
	worker := agentID(t, w)
	lead := newWriter(t, c, "lead")
	var qs []string
	for _, q := range []string{"QUESTION: scheduler clock or wall clock for the retry?", "QUESTION: may I rename waitFor across the package?"} {
		var r struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(ok(t, w, "send", map[string]any{"text": q})), &r); err != nil {
			t.Fatal(err)
		}
		if len(r.ID) != node.ShortIDLen {
			t.Fatalf("send result id %q", r.ID)
		}
		qs = append(qs, r.ID)
	}
	lead.send(localapi.SendReq{Text: "No rename.", ReplyTo: qs[1], To: []string{worker}})
	lead.send(localapi.SendReq{Text: "Scheduler clock.", ReplyTo: qs[0], To: []string{worker}})
	s := ok(t, w, "inbox", nil)
	var p struct {
		Messages []struct {
			ID     string `json:"id"`
			Parent string `json:"parent"`
			Re     string `json:"re"`
			Text   string `json:"text"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Messages) != 2 {
		t.Fatalf("inbox %s", s)
	}
	want := map[string][2]string{
		"No rename.":       {qs[1], "QUESTION: may I rename waitFor across the package?"},
		"Scheduler clock.": {qs[0], "QUESTION: scheduler clock or wall clock for the..."},
	}
	for _, m := range p.Messages {
		if len(m.ID) != node.ShortIDLen || [2]string{m.Parent, m.Re} != want[m.Text] {
			t.Fatalf("entry %+v, want parent and re %q", m, want[m.Text])
		}
	}
	if strings.Contains(s, `"seen"`) {
		var tok struct {
			Seen string `json:"seen"`
		}
		_ = json.Unmarshal([]byte(s), &tok)
		ok(t, w, "inbox", map[string]any{"seen": tok.Seen, "peek": true})
	}
	r := ok(t, w, "ack", map[string]any{"id": p.Messages[0].ID})
	var a ackOut
	if err := json.Unmarshal([]byte(r), &a); err != nil || a.Handled != p.Messages[0].ID || len(a.Report) != node.ShortIDLen {
		t.Fatalf("ack by short id: %s %v", r, err)
	}
	if out := ok(t, w, "reply", map[string]any{"id": p.Messages[1].ID, "text": "thanks"}); !strings.Contains(out, `"handled_report":"sent`) {
		t.Fatalf("reply by short id: %s", out)
	}
}

// Each page must stand on its own, including a continuation that starts
// with more answers to a question on the previous page.
func TestSiblingRepliesShareOnePreviewPerMCPPage(t *testing.T) {
	c := startDaemon(t)
	w := connect(t, c, "reader")
	reader := agentID(t, w)
	lead := newWriter(t, c, "lead")
	const question = "Which release should receive the scheduler fix?"
	parent := lead.send(localapi.SendReq{Text: question, To: []string{reader}})
	for _, answer := range []string{"First", "Second", "Third", "Fourth"} {
		lead.send(localapi.SendReq{Text: answer, ReplyTo: parent, To: []string{reader}})
	}
	read := func(args map[string]any, replies int) inboxOut {
		t.Helper()
		_, raw := readPage(t, w, args)
		var out inboxOut
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, m := range out.Messages {
			if m.Parent == "" {
				continue
			}
			if m.Parent != parent || (n == 0 && m.Re != question) || (n > 0 && m.Re != "") {
				t.Fatalf("reply %d: parent %q, preview %q", n, m.Parent, m.Re)
			}
			n++
		}
		if n != replies || out.Notice == "" {
			t.Fatalf("want %d replies and peer notice, got %s", replies, raw)
		}
		return out
	}
	first := read(map[string]any{"limit": 3, "seen": ""}, 2)
	again := read(map[string]any{"limit": 3, "seen": "", "max_bytes": 1100}, 2)
	if again.Seen == "" || again.Seen == first.Seen || again.More != first.More {
		t.Fatal("repeat page lost its token or changed boundaries")
	}
	second := read(map[string]any{"seen": again.Seen}, 2)
	last, _ := readHeld(t, w, second.Seen)
	if first.More != 2 || second.Confirmed != 3 || last.Confirmed != 2 || len(last.Messages) != 0 {
		t.Fatal("unexpected page boundaries or confirmation counts")
	}
	read(map[string]any{"thread": parent}, 4)
	recent := read(map[string]any{"recent": 5, "max_bytes": 4096}, 4)

	// Check backward paging directly. A second pass by the shim must
	// not hide a daemon that measures or returns duplicate previews.
	full, err := jsonOut(recent)
	if err != nil {
		t.Fatal(err)
	}
	for _, budget := range []int{len(full), len(full) - 1} {
		var view inboxOut
		req := localapi.ViewReq{Agent: reader, Limit: 5, MaxBytes: budget}
		if err := c.Call(t.Context(), "view_page", req, &view); err != nil {
			t.Fatal(err)
		}
		raw, err := jsonOut(view)
		if err != nil || len(raw) > budget || strings.Count(raw, `"re":`) != 1 {
			t.Fatalf("budget %d: %s (%v)", budget, raw, err)
		}
		if budget == len(full) && raw != full {
			t.Fatal("exact budget should fit the whole compact page")
		}
		if budget < len(full) && (len(view.Messages) != 4 || view.Note == "" || view.Messages[0].Re != question) {
			t.Fatalf("expected four replies and a continuation: %s", raw)
		}
	}
}

func TestPreviewCompactionMatchesRoomParentAndText(t *testing.T) {
	out := inboxOut{Notice: localapi.ToolNotice, Messages: []localapi.ToolEntry{
		{Room: "a", Parent: "one", Re: "same"},
		{Room: "b", Parent: "one", Re: "same"},
		{Room: "a", Parent: "two", Re: "same"},
		{Room: "a", Parent: "one", Re: "different"},
		{Room: "a", Parent: "one", Re: "same"},
	}}
	before, err := jsonOut(out)
	if err != nil {
		t.Fatal(err)
	}
	out.CompactPreviews()
	after, err := pageJSON(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(before)-len(after) != len(`,"re":"same"`) || strings.Count(after, `"re":"same"`) != 3 || !strings.Contains(after, `"re":"different"`) {
		t.Fatalf("only the last preview should be redundant: %s", after)
	}
}

func TestUnreadBudgetCountsOneParentPreviewPerPage(t *testing.T) {
	c := startDaemon(t)
	lead := newWriter(t, c, "lead")
	parent := lead.send(localapi.SendReq{Text: strings.Repeat("界", 55)})
	w := connect(t, c, "reader")
	reader := agentID(t, w)
	var ids []string
	for range 8 {
		id := lead.send(localapi.SendReq{Text: "done", ReplyTo: parent, To: []string{reader}})
		ids = append(ids, id)
	}
	// Measure four replies with one preview, including the daemon's
	// reserves for the confirmation count, continuation and token.
	var all localapi.InboxResp
	q := localapi.InboxReq{Agent: reader, Room: "local", Limit: len(ids)}
	if err := c.Call(t.Context(), "inbox", q, &all); err != nil || len(all.Entries) != len(ids) {
		t.Fatal(len(all.Entries), err)
	}
	out := localapi.ToolInboxOf(all.Entries[:4], 0, len(ids), nil, all.Entries[0].Room)
	out.CompactPreviews()
	out.Confirmed, out.Seen = localapi.ToolConfirmedRoom, strings.Repeat("0", localapi.ToolSeenLen)
	full, err := jsonOut(out)
	if err != nil || strings.Count(full, `"re":`) != 1 {
		t.Fatal(full, err)
	}
	q.MaxBytes = len(full)
	var legacy localapi.InboxResp
	if err := c.Call(t.Context(), "inbox", q, &legacy); err != nil || len(legacy.Entries) >= 4 || len(legacy.Entries) == 0 {
		t.Fatalf("older reader got %d replies: %v", len(legacy.Entries), err)
	}
	t.Logf("%d bytes fit %d replies with repeated previews", q.MaxBytes, len(legacy.Entries))
	seen := ""
	for start := 0; start < len(ids); start += 4 {
		p, raw := readPage(t, w, map[string]any{"room": "local", "max_bytes": q.MaxBytes, "seen": seen})
		if len(p.Messages) != 4 || p.More != len(ids)-start-4 || p.Seen == "" || strings.Count(raw, `"re":`) != 1 {
			t.Fatalf("page at %d: %s", start, raw)
		}
		for i, m := range p.Messages {
			if m.ID != ids[start+i] {
				t.Fatalf("reply %d: got %s, want %s", start+i, m.ID, ids[start+i])
			}
		}
		seen = p.Seen
	}
	if last, raw := readHeld(t, w, seen); last.Confirmed != 4 || len(last.Messages) != 0 {
		t.Fatal(raw)
	}
}
