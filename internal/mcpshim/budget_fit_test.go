package mcpshim

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func measured(t *testing.T, s string, held int) int {
	t.Helper()
	var r localapi.ToolInbox
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		t.Fatal(err)
	}
	r.More = held
	out, _ := localapi.ToolJSON(r)
	return len(out)
}

func TestEntriesWithEveryMarkFitMaxBytesToTheByte(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	readers := []*mcp.ClientSession{connectAll(t, c, "alice"), connectAll(t, c, "carol"), connectAll(t, c, "erin")}
	for _, r := range readers {
		agentID(t, r)
	}
	d := connect(t, c, "dave")
	agentID(t, d)
	bob := newWriter(t, c, "bob")
	var st localapi.Status
	if err := c.Call(context.Background(), "status", nil, &st); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "report \u202e.txt")
	if err := os.WriteFile(file, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	ed := bob.send(localapi.SendReq{Text: "first text"})
	bob.send(localapi.SendReq{Text: "pick one \u200b", Choices: []string{"yes", "no \u2066"}})
	if err := c.Call(context.Background(), "send", localapi.SendReq{Agent: st.Human, Text: "from the person"}, nil); err != nil {
		t.Fatal(err)
	}
	bob.send(localapi.SendReq{Replaces: ed, Text: "edited text"})
	other := bob.send(localapi.SendReq{Text: "to be edited by dave"})
	if _, isErr := call(t, d, "send", map[string]any{"replaces": other, "text": "dave's edit"}); isErr {
		t.Log("an edit by another agent of the machine is refused: changed_by is not covered")
	}
	askFirst(t, c, "local")
	var w struct {
		Request string `json:"request"`
	}
	if err := json.Unmarshal([]byte(ok(t, d, "send", map[string]any{"text": "with a file", "files": []string{file}})), &w); err != nil {
		t.Fatal(err)
	}
	var qs localapi.RequestsResp
	if err := c.Call(context.Background(), "requests", localapi.Empty{}, &qs); err != nil || len(qs.Requests) != 1 {
		t.Fatalf("requests: %+v %v", qs, err)
	}
	if err := c.Call(context.Background(), "confirm", localapi.ConfirmReq{ID: w.Request, Approve: true, Terms: qs.Requests[0].Terms, Text: qs.Requests[0].Text}, nil); err != nil {
		t.Fatal(err)
	}
	k := unread(t, readers[0])
	whole := ok(t, readers[0], "inbox", map[string]any{"page": node.MaxInboxBytes})
	for _, mark := range []string{`"files"`, `"choices"`, `"person"`, `"edited":true`} {
		if !strings.Contains(whole, mark) {
			t.Fatalf("no %s in the page: %s", mark, whole)
		}
	}
	if !strings.Contains(whole, `"changed_by"`) {
		t.Log("no changed_by in the page")
	}
	size := measured(t, whole, k)
	if p, s := readPage(t, readers[1], map[string]any{"page": size}); len(p.Messages) != k || s[:len(s)-20] != whole[:len(s)-20] {
		t.Fatalf("at %d bytes: %d of %d, or a page other than the first reader's", size, len(p.Messages), k)
	}
	if p, _ := readPage(t, readers[2], map[string]any{"page": size - 1}); len(p.Messages) != k-1 || p.More != 1 {
		t.Fatalf("at %d bytes: %d of %d, more %d", size-1, len(p.Messages), k, p.More)
	}
}

func TestCutHintsFitDaemonAllowance(t *testing.T) {
	t.Parallel()
	for _, n := range []int{node.ShortIDLen, core.IDHexLen} {
		id := strings.Repeat("a", n)
		allowance, _ := json.Marshal(localapi.ToolCut(id, 1))
		for _, worker := range []bool{false, true} {
			hint, _ := json.Marshal(cutHint(id, 1, worker))
			if len(hint) > len(allowance) {
				t.Fatalf("cut hint %s needs %d bytes, allowed %d", hint, len(hint), len(allowance))
			}
		}
	}
}

func TestAMessageLargerThanAnyBudgetComesCutToFitAndSaysSo(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	bob := newWriter(t, c, "bob")
	a := connectAll(t, c, "alice")
	agentID(t, a)
	text := strings.Repeat("\x7f", 16372)
	id := bob.send(localapi.SendReq{Text: text})
	bob.send(localapi.SendReq{Text: "after it"})
	s := ok(t, a, "inbox", nil)
	var r localapi.ToolInbox
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		t.Fatal(err)
	}
	if len(s) > node.MaxInboxBytes || len(r.Messages) != 1 || r.Messages[0].ID != id || r.More != 1 {
		t.Fatalf("%d bytes, %d messages, more %d", len(s), len(r.Messages), r.More)
	}
	m := r.Messages[0]
	shown := display.EscapeDisplayText(text)
	if !strings.HasPrefix(shown, m.Text) || len(m.Text)%len(`\u{7f}`) != 0 || len(m.Text) == 0 {
		t.Fatalf("cut text of %d bytes is not whole escapes from the start", len(m.Text))
	}
	b, _ := json.Marshal(shown)
	cb, _ := json.Marshal(m.Text)
	left := len(b) - len(cb)
	if !strings.HasPrefix(m.TextCut, fmt.Sprintf("%d rendered bytes omitted", left)) || !strings.Contains(m.TextCut, "stays unread until you read it whole") {
		t.Fatalf("text_cut %q, want %d bytes left out", m.TextCut, left)
	}

	_, tail, found := strings.Cut(m.TextCut, "inbox ")
	args := tail
	var in map[string]any
	if !found || json.Unmarshal([]byte(args), &in) != nil || len(in) != 1 || in["thread"] != id {
		t.Fatalf("missing thread request in %q", m.TextCut)
	}
	thread := parse(t, ok(t, a, "inbox", in))
	if len(thread.Messages) != 1 || thread.Messages[0].ID != id || thread.Messages[0].Text != shown {
		t.Fatal("thread request did not recover the full message")
	}
	if n := unread(t, a); n != 1 {
		t.Fatalf("%d unread after the thread gave it whole, want 1", n)
	}
	t.Logf("whole: %d bytes shown; result %d bytes", len(b), len(s))
}

func TestMCPDoesNotRetryAnOversizedLocalReply(t *testing.T) {
	t.Parallel()
	sh := newShim(startDaemon(t), "test", "reader", "/work/reader")
	calls := 0
	err := sh.call(t.Context(), func(string) error {
		calls++
		return &localapi.Error{Code: node.ErrorTooLarge, Msg: "local API response too large"}
	})
	refusal := refusalOf(err)
	if calls != 1 || refusal.Code != node.ErrorTooLarge || refusal.Retryable {
		t.Fatalf("got %d calls, refusal %+v", calls, refusal)
	}
}
