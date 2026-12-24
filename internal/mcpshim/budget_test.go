package mcpshim

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

type page struct {
	MarkedSeen bool `json:"marked_seen"`

	Messages []struct {
		ID      string `json:"id"`
		Kind    string `json:"kind"`
		Edited  bool   `json:"edited"`
		Room    string `json:"room_label"`
		Created string `json:"created"`
		Text    string `json:"text"`
		TextCut string `json:"text_cut"`
	} `json:"messages"`
	More   int `json:"more"`
	Rooms  []localapi.ToolRoom
	Levels []localapi.ToolLevel `json:"levels"`
	Note   string               `json:"note"`
}

func readPage(t *testing.T, cs *mcp.ClientSession, args map[string]any) (page, string) {
	t.Helper()
	s := ok(t, cs, "inbox", args)
	max := node.DefaultInboxBytes
	if m, ok := args["max_bytes"].(int); ok && m != 0 {
		max = min(m, node.MaxInboxBytes)
	}
	if len(s) > max {
		t.Fatalf("result is %d bytes, over max_bytes %d", len(s), max)
	}
	var p page
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		t.Fatalf("%v: %s", err, s)
	}
	return p, s
}

type writer struct {
	t  *testing.T
	c  *localapi.Client
	id string
}

func newWriter(t *testing.T, c *localapi.Client, label string) writer {
	t.Helper()
	var a store.Agent
	if err := c.Call(context.Background(), "register", localapi.RegisterReq{Harness: "test", Label: label, Cwd: "/work/" + label}, &a); err != nil {
		t.Fatal(err)
	}
	return writer{t, c, a.ID}
}

func (w writer) send(req localapi.SendReq) string {
	w.t.Helper()
	req.Agent = w.id
	var m localapi.SendResp
	if err := w.c.Call(context.Background(), "send", req, &m); err != nil {
		w.t.Fatalf("send: %v", err)
	}
	return node.ShortID(m.ID)
}

func unread(t *testing.T, cs *mcp.ClientSession) int {
	t.Helper()
	return parseLevels(t, ok(t, cs, "inbox", map[string]any{"peek": true})).Unread
}

func textOf(r *rand.Rand, i, n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "m%03d ", i)
	for b.Len() < n {
		switch r.IntN(10) {
		case 0:
			b.WriteString(" \u200b ")
		case 1:
			b.WriteString("\"q\"\n")
		default:
			b.WriteString("word ")
		}
	}
	return b.String()
}

func createRoom(t *testing.T, c *localapi.Client, label string) {
	t.Helper()
	var r localapi.Room
	if err := c.Call(context.Background(), "room/create", localapi.RoomReq{Room: label}, &r); err != nil {
		t.Fatal(err)
	}
}

func TestABacklogLargerThanTheBudgetIsReadInPagesWithNothingLostOrRepeated(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	createRoom(t, c, "team")
	bob := newWriter(t, c, "bob")
	a := connectAll(t, c, "alice")
	alice := agentID(t, a)
	r := rand.New(rand.NewPCG(70, 1))
	for _, max := range []int{node.MinInboxBytes * 3, 2500, 9000, node.DefaultInboxBytes, node.MaxInboxBytes} {
		want := map[string]string{}
		var order []string
		for i := 0; i < 60; i++ {
			room := []string{"", "team"}[i%2]

			size := []int{5, 120, 400, 1500, 6000}[r.IntN(5)]
			text := textOf(r, i, min(size, max/4))
			to := []string(nil)
			if i%3 == 0 {
				to = []string{alice}
			}
			id := bob.send(localapi.SendReq{Room: room, Text: text, To: to})
			want[id] = text
			order = append(order, id)
		}
		var got []string
		last := ""
		for calls := 0; ; calls++ {
			if calls > 200 {
				t.Fatalf("max %d: no end after 200 calls", max)
			}
			p, _ := readPage(t, a, map[string]any{"max_bytes": max})
			if len(p.Messages) == 0 {
				if p.More != 0 {
					t.Fatalf("max %d: empty page with more %d", max, p.More)
				}
				break
			}
			for _, m := range p.Messages {
				if m.Created < last {
					t.Fatalf("max %d: %s at %s after %s: not in place order", max, m.ID, m.Created, last)
				}
				last = m.Created
				got = append(got, m.ID)
				if want[m.ID] == "" {
					t.Fatalf("max %d: %s was not sent", max, m.ID)
				}
			}
			if left := len(want) - len(got); p.More != left || unread(t, a) != left {
				t.Fatalf("max %d: more %d, peek %d, want %d still unread", max, p.More, unread(t, a), left)
			}
		}
		slices.Sort(got)
		if len(slices.Compact(slices.Clone(got))) != len(got) {
			t.Fatalf("max %d: a message was shown twice", max)
		}
		slices.Sort(order)
		if !slices.Equal(got, order) {
			t.Fatalf("max %d: read %d of %d messages", max, len(got), len(order))
		}
	}
}

func TestTheInboxResultNeverExceedsMaxBytes(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	bob := newWriter(t, c, "bob")
	a := connectAll(t, c, "alice")
	agentID(t, a)
	r := rand.New(rand.NewPCG(70, 2))
	for i := 0; i < 80; i++ {
		bob.send(localapi.SendReq{Text: textOf(r, i, []int{1, 60, 900, 5000, 12000}[r.IntN(5)])})
	}
	for calls := 0; calls < 200; calls++ {
		max := node.MinInboxBytes + r.IntN(node.MaxInboxBytes-node.MinInboxBytes+1)
		s, isErr := call(t, a, "inbox", map[string]any{"max_bytes": max})
		if isErr {
			if !strings.Contains(s, node.ErrorTooLarge) {
				t.Fatalf("max %d: %s", max, s)
			}
			continue
		}
		if len(s) > max {
			t.Fatalf("result is %d bytes, over max_bytes %d", len(s), max)
		}
		var p page
		if err := json.Unmarshal([]byte(s), &p); err != nil {
			t.Fatal(err)
		}
		if len(p.Messages) == 0 {
			return
		}
	}
	t.Fatal("the backlog was not read in 200 calls")
}

func TestAnOldestMessageTooLargeForTheBudgetIsRefusedWithTheSizeItNeeds(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	bob := newWriter(t, c, "bob")
	a := connectAll(t, c, "alice")
	agentID(t, a)
	big := bob.send(localapi.SendReq{Text: strings.Repeat("abcdefgh ", 1000)})
	small := bob.send(localapi.SendReq{Text: "after the big one"})
	ref := refusal(t, a, "inbox", map[string]any{"max_bytes": 2000})
	if ref.Code != node.ErrorTooLarge || ref.Retryable || !strings.Contains(ref.Error, "this page stays unread") {
		t.Fatalf("refusal %+v", ref)
	}
	f := strings.Fields(ref.Error[strings.LastIndex(ref.Error, "max_bytes "):])
	need, err := strconv.Atoi(f[1])
	if err != nil || need <= 9000 || need > 9600 || !strings.Contains(ref.Error, "at least") {
		t.Fatalf("needs %q in %q", f[1], ref.Error)
	}
	if n := unread(t, a); n != 2 {
		t.Fatalf("after the refusal %d unread, want 2", n)
	}
	p, s := readPage(t, a, map[string]any{"max_bytes": need})
	if len(p.Messages) != 1 || p.Messages[0].ID != big || p.More != 1 || len(s) > need {
		t.Fatalf("with max_bytes %d: %s", need, s)
	}
	if p, _ := readPage(t, a, nil); len(p.Messages) != 1 || p.Messages[0].ID != small || p.More != 0 {
		t.Fatalf("then %+v", p)
	}

	hidden := bob.send(localapi.SendReq{Text: strings.Repeat("\u200b", 5400)})
	bob.send(localapi.SendReq{Text: "after the hidden one"})
	ref = refusal(t, a, "inbox", nil)
	if ref.Code != node.ErrorTooLarge || !strings.Contains(ref.Error, "more than any max_bytes holds") || !strings.Contains(ref.Error, fmt.Sprintf("max_bytes %d", node.MaxInboxBytes)) {
		t.Fatalf("refusal %+v", ref)
	}
	s = ok(t, a, "inbox", map[string]any{"max_bytes": node.MaxInboxBytes})
	var alone page
	if err := json.Unmarshal([]byte(s), &alone); err != nil || len(alone.Messages) != 1 || alone.Messages[0].ID != hidden || alone.More != 1 || len(s) > node.MaxInboxBytes || alone.Messages[0].TextCut == "" {
		t.Fatalf("at the ceiling: %d bytes, more %d", len(s), alone.More)
	}
	if n := unread(t, a); n != 2 {
		t.Fatalf("%d unread after the hidden one came cut, want 2", n)
	}
	ok(t, a, "inbox", map[string]any{"thread": hidden})
	if n := unread(t, a); n != 1 {
		t.Fatalf("%d unread after the hidden one was read whole, want 1", n)
	}
}

func TestLimitAndMaxBytesTogetherWhicheverBindsFirst(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	bob := newWriter(t, c, "bob")
	a := connectAll(t, c, "alice")
	agentID(t, a)
	for i := 0; i < 30; i++ {
		bob.send(localapi.SendReq{Text: fmt.Sprintf("m%02d %s", i, strings.Repeat("x", 300))})
	}
	p, _ := readPage(t, a, map[string]any{"limit": 4, "max_bytes": node.MaxInboxBytes})
	if len(p.Messages) != 4 || p.More != 26 {
		t.Fatalf("limit binds: %d, more %d", len(p.Messages), p.More)
	}
	p, _ = readPage(t, a, map[string]any{"limit": 20, "max_bytes": 2000})
	if len(p.Messages) < 2 || len(p.Messages) > 4 || p.More != 26-len(p.Messages) {
		t.Fatalf("max_bytes binds: %d, more %d", len(p.Messages), p.More)
	}
	n := len(p.Messages)
	p, _ = readPage(t, a, map[string]any{"limit": 200})
	if len(p.Messages) != 26-n || p.More != 0 || p.Messages[0].Text[:3] != fmt.Sprintf("m%02d", 4+n) {
		t.Fatalf("the rest: %d, more %d", len(p.Messages), p.More)
	}
}

func TestTheDefaultBudgetAppliesWhenMaxBytesIsAbsent(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	bob := newWriter(t, c, "bob")
	a := connectAll(t, c, "alice")
	agentID(t, a)
	for i := 0; i < 60; i++ {
		bob.send(localapi.SendReq{Text: strings.Repeat("y", 1000)})
	}
	p, s := readPage(t, a, map[string]any{})
	if len(p.Messages) < 10 || len(p.Messages) >= 50 || p.More != 60-len(p.Messages) || len(s) > node.DefaultInboxBytes {
		t.Fatalf("default page: %d messages, more %d, %d bytes", len(p.Messages), p.More, len(s))
	}

	unread(t, a)
	var in localapi.InboxResp
	if err := c.Call(context.Background(), "inbox", localapi.InboxReq{Agent: agentID(t, a)}, &in); err != nil {
		t.Fatal(err)
	}
	if left := 60 - len(p.Messages); len(in.Entries) != min(left, node.DefaultInboxLimit) || in.More != left-len(in.Entries) {
		t.Fatalf("local API without max_bytes: %d entries, more %d", len(in.Entries), in.More)
	}
}

func TestMaxBytesIsCheckedAndCountsTheLevelsOfTheSameCall(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	for i := 0; i < 6; i++ {
		createRoom(t, c, fmt.Sprint("room", i))
	}
	bob := newWriter(t, c, "bob")
	a := connectAll(t, c, "alice")
	agentID(t, a)
	for _, args := range []map[string]any{
		{"max_bytes": 511}, {"max_bytes": 1}, {"max_bytes": -1},
		{"max_bytes": 1000, "peek": true, "level": "none"}, {"max_bytes": 1000, "recent": 5, "level": "none"},
		{"max_bytes": 1000, "fetch": strings.Repeat("0", 64)},
	} {
		if r := refusal(t, a, "inbox", args); r.Code != node.ErrorInvalid || !strings.Contains(r.Error, "max_bytes") {
			t.Errorf("%v: %+v", args, r)
		}
	}

	bob.send(localapi.SendReq{Text: strings.Repeat("y", 1000)})
	if p, s := readPage(t, a, map[string]any{"max_bytes": 0}); len(p.Messages) != 1 || len(s) > node.DefaultInboxBytes {
		t.Fatalf("max_bytes 0: %s", s)
	}
	for i := 0; i < 20; i++ {
		bob.send(localapi.SendReq{Room: fmt.Sprint("room", i%6), Text: strings.Repeat("z", 200)})
	}
	p, _ := readPage(t, a, map[string]any{"level": "all", "max_bytes": 2500})
	if len(p.Levels) != 7 || len(p.Messages) == 0 || p.More != 20-len(p.Messages) {
		t.Fatalf("levels %d, messages %d, more %d", len(p.Levels), len(p.Messages), p.More)
	}
}
