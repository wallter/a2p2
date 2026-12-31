package mcpshim

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const workerToolBytes = 1000

func TestAWorkerAndItsLeadTalk(t *testing.T) {
	t.Parallel()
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
	in = ok(t, w, "inbox", nil)
	var page localapi.ToolInbox
	if err := json.Unmarshal([]byte(in), &page); err != nil || len(page.Messages) != 2 {
		t.Fatalf("the worker read %s", in)
	}
	senders := map[string]string{}
	for _, m := range page.Messages {
		senders[m.Text] = m.From
	}
	if !strings.HasPrefix(senders["Call it box."], "lead@") || !strings.HasPrefix(senders["Here is a note."], "other@") {
		t.Fatalf("wrong authors: %s", in)
	}
	if next := ok(t, w, "inbox", nil); next != `{"messages":[]}` {
		t.Fatalf("after the page: %s", next)
	}
}

func TestWorkerMentionsReachOnlyTheLead(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	lead, other := connect(t, c, "lead"), connect(t, c, "other")
	id := agentID(t, lead)
	w := connectStarted(t, c, "worker", "lead")
	ok(t, other, "send", map[string]any{"text": "Please check @worker"})
	brief := parseEntries(t, ok(t, w, "inbox", nil))
	if len(brief) != 1 {
		t.Fatal("ordinary mention did not reach the worker")
	}
	const body = "DONE: checked @other @human @ghost @other@00000000"
	for _, args := range []map[string]any{
		{"text": body},
		{"text": body, "reply_to": brief[0].ID},
		{"text": "@everyone DONE: 2"},
	} {
		if result := ok(t, w, "send", args); strings.Contains(result, "@ghost") {
			t.Fatalf("worker send tried to resolve a mention: %s", result)
		}
		page := parseEntries(t, ok(t, lead, "inbox", nil))
		if len(page) != 1 || page[0].Text != args["text"] || len(page[0].To) != 1 || page[0].To[0] != id {
			t.Fatalf("want the original text addressed only to %s, got %+v", id, page)
		}
		if parent, _ := args["reply_to"].(string); page[0].Parent != parent {
			t.Fatalf("reply parent %q, want %q", page[0].Parent, parent)
		}
		if !isEmpty(t, ok(t, other, "inbox", nil)) {
			t.Fatal("a worker message reached another agent")
		}
	}
}

func TestAWorkerReachesOnlyItsLead(t *testing.T) {
	t.Parallel()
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
	for _, name := range []string{"ask_human", "create_room", "peers", "reply", "ack", "whoami"} {
		if res, err := w.CallTool(t.Context(), &mcp.CallToolParams{Name: name}); err == nil && !res.IsError {
			t.Errorf("a worker has the tool %s", name)
		}
	}
	if in := ok(t, lead, "inbox", nil); strings.Contains(in, `"text"`) {
		t.Errorf("a refused send arrived: %s", in)
	}
}

func TestAWorkersToolsAreSmall(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	sh := newShim(startDaemon(t), "test", "worker", "/w")
	for _, bad := range []string{"human", "lead@00000000", "a b", "@", "lead@"} {
		if id, err := sh.leadID(t.Context(), bad); err == nil {
			t.Errorf("%q was taken as %s", bad, id)
		}
	}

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
	t.Parallel()
	c := startDaemon(t)
	lead := newWriter(t, c, "lead")
	lead.send(localapi.SendReq{Text: "earlier room talk"})
	w := connectStarted(t, c, "worker", "lead")
	if got := ok(t, w, "inbox", nil); got != `{"messages":[]}` {
		t.Fatalf("worker should not be offered room history: %s", got)
	}

	big := lead.send(localapi.SendReq{To: []string{"worker"}, Text: strings.Repeat("\u200b", 2300)})
	tail := lead.send(localapi.SendReq{To: []string{"worker"}, Text: strings.Repeat("x", 12000)})
	var first page
	if err := json.Unmarshal([]byte(ok(t, w, "inbox", nil)), &first); err != nil || len(first.Messages) != 1 || first.Messages[0].ID != big || first.Messages[0].TextCut != "" || first.More != 1 {
		t.Fatalf("expected the full first message: %v %+v", err, first.More)
	}
	next, _ := readPage(t, w, nil)
	if len(next.Messages) != 1 || next.Messages[0].ID != tail {
		t.Fatal("expected the remaining message")
	}
	if got := ok(t, w, "inbox", nil); got != `{"messages":[]}` {
		t.Fatalf("last page: %s", got)
	}
}

func TestWorkerCanAskItsLeadAboutCutMail(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	lead := connect(t, c, "lead")
	agentID(t, lead)
	other := newWriter(t, c, "other")
	w := connectStarted(t, c, "worker", "lead")
	ok(t, w, "inbox", nil)
	text := hiddenText(5000)
	big := other.send(localapi.SendReq{To: []string{"worker"}, Text: text})
	p, _ := readPage(t, w, map[string]any{"max_bytes": node.MaxInboxBytes})
	if len(p.Messages) != 1 || p.Messages[0].ID != big {
		t.Fatal("missing cut page")
	}
	hint := p.Messages[0].TextCut
	full, _ := json.Marshal(display.EscapeDisplayText(text))
	shown, _ := json.Marshal(p.Messages[0].Text)
	if !strings.HasPrefix(hint, strconv.Itoa(len(full)-len(shown))+" rendered bytes") || !strings.Contains(hint, "send") ||
		!strings.Contains(hint, "lead") || strings.Contains(hint, "thread") {
		t.Fatalf("worker recovery hint: %q", hint)
	}

	question := "Message " + big + " was cut. Can you clarify the task?"
	ok(t, w, "send", map[string]any{"text": question})
	var u localapi.Unread
	if err := c.Call(t.Context(), "unread", localapi.UnreadReq{Agent: other.id}, &u); err != nil || u.Count != 0 {
		t.Fatalf("unexpected mail for original sender: %d, %v", u.Count, err)
	}
	mail, _ := readHeld(t, lead)
	if len(mail.Messages) != 1 || mail.Messages[0].Text != question {
		t.Fatalf("lead got %d messages, expected only the question", len(mail.Messages))
	}
	ok(t, lead, "send", map[string]any{"text": "Run the tests.", "to": []string{"worker"}})
	next, _ := readHeld(t, w)
	if len(next.Messages) != 1 || next.Messages[0].Text != "Run the tests." {
		t.Fatal("a worker did not get past the cut message")
	}
	if done, _ := readHeld(t, w); len(done.Messages) != 0 {
		t.Fatal("clarification repeated or unconfirmed")
	}
}
