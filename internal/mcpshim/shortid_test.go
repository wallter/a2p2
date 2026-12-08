package mcpshim

import (
	"context"
	"encoding/json"
	"slices"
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

// A reader that does not ask for short ids (an MCP server older than the
// daemon) is measured with full ids: its page, which it shows with full
// ids, stays within max_bytes (D70).
func TestAnInboxPageForAReaderWithoutShortIDsIsMeasuredWithFullIDs(t *testing.T) {
	c := startDaemon(t)
	w := connect(t, c, "worker")
	worker := agentID(t, w)
	bob := newWriter(t, c, "bob")
	for i := 0; i < 40; i++ {
		bob.send(localapi.SendReq{Text: "a short note", To: []string{worker}})
	}
	for _, short := range []bool{false, true} {
		var res localapi.InboxResp
		if err := c.Call(context.Background(), "inbox", localapi.InboxReq{Agent: worker, MaxBytes: 2000, ShortIDs: short}, &res); err != nil {
			t.Fatal(err)
		}
		es := slices.Clone(res.Entries)
		for i := range es {
			es[i].IDsFull = !short
		}
		out := localapi.ToolInboxOf(es, len(res.Waiting), res.More, nil, "")
		out.Seen = strings.Repeat("0", localapi.ToolSeenLen)
		s, _ := localapi.ToolJSON(out)
		if len(res.Entries) == 0 || len(s) > 2000 {
			t.Fatalf("short %v: %d entries, %d bytes", short, len(res.Entries), len(s))
		}
		t.Logf("short ids %v: %d entries in 2,000 bytes", short, len(res.Entries))
	}
}
