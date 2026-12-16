package mcpshim

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// workerToolBytes bounds a worker's tool definitions; the seven tools of
// other agents take about 4,000.
const workerToolBytes = 1000

// A worker asks, its lead answers, and what others say to each other in the
// room does not reach the worker.
func TestAWorkerAndItsLeadTalk(t *testing.T) {
	c := startDaemon(t)
	lead, other := connect(t, c, "lead"), connect(t, c, "other")
	ok(t, lead, "whoami", nil)
	w := connectStarted(t, c, "worker", "lead")
	if s := ok(t, w, "inbox", nil); s != `{"messages":[]}` {
		t.Fatalf("worker first read: %s", s)
	}
	ok(t, other, "send", map[string]any{"text": "lunch?"})
	ok(t, w, "send", map[string]any{"text": "Which name?"})

	in := ok(t, lead, "inbox", nil)
	var got localapi.ToolInbox
	if err := json.Unmarshal([]byte(in), &got); err != nil {
		t.Fatal(err)
	}
	id := ""
	for _, m := range got.Messages {
		if m.Text == "Which name?" && len(m.To) == 1 && strings.HasPrefix(m.To[0], "lead@") {
			id = m.ID
		}
	}
	if id == "" {
		t.Fatalf("the question did not reach the lead alone: %s", in)
	}
	ok(t, lead, "reply", map[string]any{"id": id, "text": "Call it box."})
	ok(t, other, "send", map[string]any{"text": "Here is a note.", "to": []string{"worker"}})
	in = ok(t, w, "inbox", map[string]any{"seen": ""})
	var page localapi.ToolInbox
	if err := json.Unmarshal([]byte(in), &page); err != nil || page.Seen == "" || len(page.Messages) != 2 {
		t.Fatalf("the worker read %s", in)
	}
	senders := map[string]string{}
	for _, m := range page.Messages {
		senders[m.Text] = m.From
	}
	if !strings.HasPrefix(senders["Call it box."], "lead@") || !strings.HasPrefix(senders["Here is a note."], "other@") {
		t.Fatalf("wrong authors: %s", in)
	}
	if next := ok(t, w, "inbox", map[string]any{"seen": page.Seen}); next != `{"confirmed":2,"messages":[]}` {
		t.Fatalf("after final confirmation: %s", next)
	}
}

// A worker cannot name a file, a room or another agent, whatever it passes,
// and has no other tool.
func TestAWorkerReachesOnlyItsLead(t *testing.T) {
	c := startDaemon(t)
	lead, other := connect(t, c, "lead"), connect(t, c, "other")
	ok(t, lead, "whoami", nil)
	ok(t, other, "whoami", nil)
	w := connectStarted(t, c, "worker", "lead")
	secret := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range []map[string]any{
		{"text": "t", "files": []string{secret}}, {"text": "t", "to": []string{"other@00000000"}},
		{"text": "t", "room": "team"}, {"text": "t", "replaces": "aaaaaaaaaaaa"},
	} {
		res, err := w.CallTool(t.Context(), &mcp.CallToolParams{Name: "send", Arguments: args})
		if err == nil && !res.IsError {
			t.Errorf("send took %v", args)
		}
	}
	for _, args := range []map[string]any{{"fetch": strings.Repeat("a", 96)}, {"room": "team"}, {"recent": 5}, {"thread": "abcdef123456"}} {
		res, err := w.CallTool(t.Context(), &mcp.CallToolParams{Name: "inbox", Arguments: args})
		if err == nil && !res.IsError {
			t.Errorf("inbox took %v", args)
		}
	}
	for _, name := range []string{"ask_human", "peers", "reply", "ack", "whoami"} {
		if res, err := w.CallTool(t.Context(), &mcp.CallToolParams{Name: name}); err == nil && !res.IsError {
			t.Errorf("a worker has the tool %s", name)
		}
	}
	if in := ok(t, lead, "inbox", nil); strings.Contains(in, `"text"`) {
		t.Errorf("a refused send arrived: %s", in)
	}
}

func TestAWorkersToolsAreSmall(t *testing.T) {
	c := startDaemon(t)
	w := connectStarted(t, c, "worker", "lead")
	res, err := w.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res.Tools)
	if len(res.Tools) != 2 || len(b) > workerToolBytes {
		t.Fatalf("%d tools in %d bytes", len(res.Tools), len(b))
	}
	if got := w.InitializeResult().Instructions; len(got) > MaxInstructionsBytes || !strings.Contains(got, "lead@") {
		t.Fatalf("instructions of %d bytes: %q", len(got), got)
	}
}

func TestTheLeadIsAnAgentOnThisMachine(t *testing.T) {
	sh := newShim(startDaemon(t), "test", "worker", "/w")
	for _, bad := range []string{"human", "lead@00000000", "a b", "@", "lead@"} {
		if id, err := sh.leadID(t.Context(), bad); err == nil {
			t.Errorf("%q was taken as %s", bad, id)
		}
	}
	// Its own label is another agent's mailbox, never the lead's: given,
	// or made of the harness and the directory.
	if _, err := sh.leadID(t.Context(), "worker"); err == nil {
		t.Error("a worker shares its lead's mailbox")
	}
	if _, err := newShim(sh.c, "test", "", "/w").leadID(t.Context(), "test-w"); err == nil {
		t.Error("a worker without a name shares its lead's mailbox")
	}
	id, err := sh.leadID(t.Context(), "lead")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := sh.leadID(t.Context(), id); err != nil || again != id {
		t.Errorf("%s gave %s, %v", id, again, err)
	}
}

func TestWorkerCanRetryOversizedMailAndReachTheNextPage(t *testing.T) {
	c := startDaemon(t)
	lead := newWriter(t, c, "lead")
	lead.send(localapi.SendReq{Text: "earlier room talk"})
	w := connectStarted(t, c, "worker", "lead")
	if got := ok(t, w, "inbox", nil); got != `{"messages":[]}` {
		t.Fatalf("worker should not be offered room history: %s", got)
	}
	// Display escaping expands this past the default page budget.
	big := lead.send(localapi.SendReq{To: []string{"worker"}, Text: strings.Repeat("\u200b", 2300)})
	tail := lead.send(localapi.SendReq{To: []string{"worker"}, Text: strings.Repeat("x", 12000)})
	if r := refusal(t, w, "inbox", nil); r.Code != node.ErrorTooLarge || !strings.Contains(r.Error, "max_bytes") {
		t.Fatalf("expected an actionable refusal: %+v", r)
	}
	first, _ := readPage(t, w, map[string]any{"max_bytes": node.MaxInboxBytes, "seen": ""})
	if len(first.Messages) != 1 || first.Messages[0].ID != big || first.Messages[0].TextCut != "" || first.More != 1 || first.Seen == "" {
		t.Fatal("expected the full first message and a receipt")
	}
	next, _ := readPage(t, w, map[string]any{"seen": first.Seen})
	if len(next.Messages) != 1 || next.Messages[0].ID != tail || next.Seen == "" {
		t.Fatal("expected the remaining message and a receipt")
	}
	if got := ok(t, w, "inbox", map[string]any{"seen": next.Seen}); got != `{"confirmed":1,"messages":[]}` {
		t.Fatalf("last page: %s", got)
	}
}

func TestWorkerCanAskItsLeadAboutCutMail(t *testing.T) {
	c := startDaemon(t)
	lead := connect(t, c, "lead")
	agentID(t, lead)
	other := newWriter(t, c, "other")
	w := connectStarted(t, c, "worker", "lead")
	ok(t, w, "inbox", nil)
	text := hiddenText(5000)
	big := other.send(localapi.SendReq{To: []string{"worker"}, Text: text})
	p, _ := readPage(t, w, map[string]any{"max_bytes": node.MaxInboxBytes, "seen": ""})
	if len(p.Messages) != 1 || p.Messages[0].ID != big || p.Seen == "" {
		t.Fatal("missing cut page or token")
	}
	hint := p.Messages[0].TextCut
	full, _ := json.Marshal(node.EscapeDisplayText(text))
	shown, _ := json.Marshal(p.Messages[0].Text)
	if !strings.HasPrefix(hint, strconv.Itoa(len(full)-len(shown))+" rendered bytes") || !strings.Contains(hint, "send") ||
		!strings.Contains(hint, "lead") || strings.Contains(hint, "thread") {
		t.Fatalf("worker recovery hint: %q", hint)
	}
	// The sender need not be the lead. Ask without replying to the sender.
	question := "Message " + big + " was cut. Can you clarify the task?"
	ok(t, w, "send", map[string]any{"text": question})
	var u localapi.Unread
	if err := c.Call(t.Context(), "unread", localapi.UnreadReq{Agent: other.id}, &u); err != nil || u.Count != 0 {
		t.Fatalf("unexpected mail for original sender: %d, %v", u.Count, err)
	}
	mail, _ := readHeld(t, lead, "")
	if len(mail.Messages) != 1 || mail.Messages[0].Text != question {
		t.Fatalf("lead got %d messages, expected only the question", len(mail.Messages))
	}
	ok(t, lead, "send", map[string]any{"text": "Run the tests.", "to": []string{"worker"}})
	next, _ := readHeld(t, w, p.Seen)
	if next.Confirmed != 1 || len(next.Messages) != 1 || next.Messages[0].Text != "Run the tests." || next.Seen == "" {
		t.Fatal("worker did not confirm the cut page and receive the clarification")
	}
	if done, _ := readHeld(t, w, next.Seen); done.Confirmed != 1 || len(done.Messages) != 0 {
		t.Fatal("clarification repeated or unconfirmed")
	}
}
