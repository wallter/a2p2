package mcpshim

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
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
	More int    `json:"more"`
	Note string `json:"note"`
}

func readPage(t *testing.T, cs *mcp.ClientSession, args map[string]any) (page, string) {
	t.Helper()
	s := ok(t, cs, "inbox", args)
	max := node.DefaultInboxBytes
	m, ok := args["page"].(int)
	if w, isWorker := args["max_bytes"].(int); isWorker {
		m, ok = w, true
	}
	if ok && m != 0 {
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
			p, _ := readPage(t, a, map[string]any{"page": max})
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
		s := ok(t, a, "inbox", map[string]any{"page": max})
		var p page
		if err := json.Unmarshal([]byte(s), &p); err != nil {
			t.Fatal(err)
		}
		// Only an entry larger than the page may pass it, and it comes alone.
		if len(s) > node.MaxInboxBytes || len(s) > max && len(p.Messages) != 1 {
			t.Fatalf("result is %d bytes, over the page of %d: %d messages", len(s), max, len(p.Messages))
		}
		for _, m := range p.Messages {
			if m.TextCut != "" {
				ok(t, a, "inbox", map[string]any{"thread": m.ID})
			}
		}
		if len(p.Messages) == 0 {
			return
		}
	}
	t.Fatal("the backlog was not read in 200 calls")
}

func TestAnOldestMessageLargerThanAPageComesAlone(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	bob := newWriter(t, c, "bob")
	a := connectAll(t, c, "alice")
	agentID(t, a)
	big := bob.send(localapi.SendReq{Text: strings.Repeat("abcdefgh ", 1000)})
	small := bob.send(localapi.SendReq{Text: "after the big one"})
	var p page
	s := ok(t, a, "inbox", map[string]any{"page": 2000})
	if err := json.Unmarshal([]byte(s), &p); err != nil || len(p.Messages) != 1 || p.Messages[0].ID != big || p.Messages[0].TextCut != "" || p.More != 1 {
		t.Fatalf("larger than the page: %v: %.300s", err, s)
	}
	if p, _ := readPage(t, a, nil); len(p.Messages) != 1 || p.Messages[0].ID != small || p.More != 0 {
		t.Fatalf("then %+v", p)
	}

	hidden := bob.send(localapi.SendReq{Text: strings.Repeat("\u200b", 5400)}) // past the most a result holds
	bob.send(localapi.SendReq{Text: "after the hidden one"})
	var alone page
	s = ok(t, a, "inbox", nil)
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
