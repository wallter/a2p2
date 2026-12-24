package mcpshim

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	whole := ok(t, readers[0], "inbox", map[string]any{"max_bytes": node.MaxInboxBytes})
	for _, mark := range []string{`"files"`, `"choices"`, `"person"`, `"edited":true`} {
		if !strings.Contains(whole, mark) {
			t.Fatalf("no %s in the page: %s", mark, whole)
		}
	}
	if !strings.Contains(whole, `"changed_by"`) {
		t.Log("no changed_by in the page")
	}
	size := measured(t, whole, k)
	if p, s := readPage(t, readers[1], map[string]any{"max_bytes": size}); len(p.Messages) != k || s[:len(s)-20] != whole[:len(s)-20] {
		t.Fatalf("at %d bytes: %d of %d, or a page other than the first reader's", size, len(p.Messages), k)
	}
	if p, _ := readPage(t, readers[2], map[string]any{"max_bytes": size - 1}); len(p.Messages) != k-1 || p.More != 1 {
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
	ref := refusal(t, a, "inbox", nil)
	if ref.Code != node.ErrorTooLarge || !strings.Contains(ref.Error, "more than any max_bytes holds") || !strings.Contains(ref.Error, fmt.Sprintf("max_bytes %d to read it with its text cut", node.MaxInboxBytes)) {
		t.Fatalf("refusal %+v", ref)
	}
	s := ok(t, a, "inbox", map[string]any{"max_bytes": node.MaxInboxBytes})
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

func TestARequestAboveTheCeilingIsReadAtTheCeilingAndSaysSo(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	bob := newWriter(t, c, "bob")
	a := connectAll(t, c, "alice")
	agentID(t, a)
	for i := 0; i < 50; i++ {
		bob.send(localapi.SendReq{Text: fmt.Sprintf("m%02d %s", i, strings.Repeat("y", 1000))})
	}
	note := fmt.Sprintf(`"note":"max_bytes above %d was read as %d`, node.MaxInboxBytes, node.MaxInboxBytes)
	for _, max := range []int{node.MaxInboxBytes + 1, 40000, 1 << 30} {
		s := ok(t, a, "inbox", map[string]any{"max_bytes": max, "limit": 1})
		if len(s) > node.MaxInboxBytes || !strings.Contains(s, note) {
			t.Fatalf("max_bytes %d: %d bytes: %s", max, len(s), s)
		}
	}
	s := ok(t, a, "inbox", map[string]any{"max_bytes": 40000})
	var p localapi.ToolInbox
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		t.Fatal(err)
	}
	if len(s) > node.MaxInboxBytes || len(p.Messages) <= 20 || p.More != 47-len(p.Messages) || !strings.Contains(s, note) {
		t.Fatalf("%d bytes, %d messages, more %d", len(s), len(p.Messages), p.More)
	}
	if n := unread(t, a); n != p.More {
		t.Fatalf("%d unread, more %d", n, p.More)
	}
	for more := p.More; more > 0; {
		next, _ := readPage(t, a, nil)
		more = next.More
	}

	big := bob.send(localapi.SendReq{Text: strings.Repeat("\x7f", 16000)})
	q, s := readPage(t, a, map[string]any{"max_bytes": 40000})
	if len(q.Messages) != 1 || q.Messages[0].ID != big || q.Messages[0].TextCut == "" || !strings.Contains(s, note) {
		t.Fatalf("above the ceiling: %d bytes, %d messages", len(s), len(q.Messages))
	}
	if n := unread(t, a); n != 1 {
		t.Fatalf("%d unread after a cut page, want 1", n)
	}
}

func TestPeekSharesFirstLinesAcrossRoomsBeforeTrimming(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	createRoom(t, c, "team")
	bob := newWriter(t, c, "bob")
	a := connectAll(t, c, "alice")
	agentID(t, a)
	for i := range 12 {
		bob.send(localapi.SendReq{Text: fmt.Sprintf("local %d %s", i, strings.Repeat("界", 64))})
	}
	bob.send(localapi.SendReq{Room: "team", Text: "team news"})
	peek := func(max int) peekOut {
		t.Helper()
		text := ok(t, a, "inbox", map[string]any{"peek": true, "max_bytes": max})
		var p peekOut
		if json.Unmarshal([]byte(text), &p) != nil || p.Unread != 13 || len(p.Rooms) != 2 || p.MarkedSeen || max > 0 && len(text) > max {
			t.Fatal(text)
		}
		return p
	}

	if rooms := peek(512); len(rooms.First) != 0 || rooms.FirstOmitted != 10 || rooms.Notice != notice {
		t.Fatalf("rooms only: %+v", rooms)
	}
	full := peek(0)
	if len(full.First) != 10 || full.FirstOmitted != 0 || full.First[1].Line != "team news" || full.First[1].Room != "team" {
		t.Fatalf("full peek: %+v", full.First)
	}
	for i, f := range slices.Delete(slices.Clone(full.First), 1, 2) {
		if f.Room != "local" || !strings.HasPrefix(f.Line, fmt.Sprintf("local %d ", i)) {
			t.Fatalf("local line %d: %+v", i, f)
		}
	}
	want := full
	want.First, want.FirstOmitted = full.First[:2], 8
	encoded, err := jsonOut(want)
	if err != nil {
		t.Fatal(err)
	}
	got := peek(len(encoded))
	if !slices.Equal(got.First, want.First) || got.FirstOmitted != 8 {
		t.Fatalf("budgeted peek: %+v", got)
	}
	if unread(t, a) != 13 {
		t.Fatal("peek moved the cursor")
	}
}

func TestPeekBudgetFitsEveryPrefixExactly(t *testing.T) {
	t.Parallel()
	p := peekOut{Notice: notice, Unread: 11, Rooms: []peekRoom{{Unread: 11}}}
	for i := range 10 {
		p.First = append(p.First, peekLine{Line: strings.Repeat("界\n\"<&", i+1)})
	}
	var previous string
	for n := 0; n <= len(p.First); n++ {
		want := p
		want.First, want.FirstOmitted = p.First[:n], len(p.First)-n
		text, err := jsonOut(want)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := p.encode(len(text)); err != nil || got != text {
			t.Fatalf("%d lines at exact budget: %q %v", n, got, err)
		}
		if got, err := p.encode(len(text) - 1); got != previous || (err != nil) != (n == 0) {
			t.Fatalf("%d lines one byte short: %q %v", n, got, err)
		}
		previous = text
	}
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
