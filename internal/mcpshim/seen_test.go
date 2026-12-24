package mcpshim

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

type heldPage struct {
	Messages []struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	} `json:"messages"`
	More int    `json:"more"`
	Note string `json:"note"`
}

func readHeld(t *testing.T, cs *mcp.ClientSession) (heldPage, string) {
	t.Helper()
	s := ok(t, cs, "inbox", nil)
	var p heldPage
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		t.Fatalf("%v: %s", err, s)
	}
	return p, s
}

func ids(p heldPage) []string {
	var out []string
	for _, m := range p.Messages {
		out = append(out, m.ID)
	}
	return out
}

func TestAnInboxPageIsMarkedSeenAsItIsGiven(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, other := connectAll(t, c, "alice"), connect(t, c, "alice")
	agentID(t, a)
	agentID(t, other)
	bob := newWriter(t, c, "bob")
	sent := []string{bob.send(localapi.SendReq{Text: "one"}), bob.send(localapi.SendReq{Text: "two"})}
	if n := unread(t, a); n != 2 || unread(t, a) != 2 {
		t.Fatalf("a peek marks something: %d unread", n)
	}
	if p, _ := readHeld(t, a); !slices.Equal(ids(p), sent) {
		t.Fatalf("first read: %+v", p)
	}
	for _, cs := range []*mcp.ClientSession{a, other} {
		if _, s := readHeld(t, cs); s != `{"messages":[]}` {
			t.Fatalf("shown again: %s", s)
		}
	}
	bob.send(localapi.SendReq{Replaces: sent[0], Text: "one, corrected"})
	if p, s := readHeld(t, a); len(p.Messages) != 1 || !strings.Contains(s, "one, corrected") {
		t.Fatalf("an edit is new mail: %s", s)
	}
}

func TestAMessageCutToFitStaysUnreadUntilItIsReadWhole(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connectAll(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	most := map[string]any{"max_bytes": node.MaxInboxBytes}
	stillCut := func() {
		t.Helper()
		if p, s := readPage(t, a, most); len(p.Messages) != 1 || !strings.Contains(p.Messages[0].TextCut, "stays unread until you read it whole") {
			t.Fatalf("%d bytes, %d messages", len(s), len(p.Messages))
		}
	}
	for _, view := range []map[string]any{{"thread": ""}, {"recent": 1}, {"recent": 1, "level": "all"}, {"thread": "", "level": "all"}} {
		id := bob.send(localapi.SendReq{Text: strings.Repeat("\x7f", 16000)})
		if _, ok := view["thread"]; ok {
			view["thread"] = id
		}
		stillCut()
		stillCut()
		refusal(t, a, "inbox", map[string]any{"thread": id, "max_bytes": node.MinInboxBytes})
		stillCut()
		if s := ok(t, a, "inbox", view); strings.Contains(s, "completed") {
			t.Fatalf("%v: the model is shown what is for the program", view)
		}
		if p, _ := readHeld(t, a); len(p.Messages) != 0 {
			t.Fatalf("still unread after %v gave it whole", view)
		}
	}
}

func TestAnEmptyInboxSaysOnceWhatItsLevelLeftOut(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	bob.send(localapi.SendReq{Text: "to the room"})
	p, s := readHeld(t, a)
	if len(p.Messages) != 0 || !strings.Contains(p.Note, "1 ") || !strings.HasSuffix(p.Note, `: inbox {"skipped":true}.`) {
		t.Fatal(s)
	}
	if _, s := readHeld(t, a); s != `{"messages":[]}` {
		t.Fatalf("said again: %s", s)
	}
	bob.send(localapi.SendReq{Text: "another"})
	if p, s := readHeld(t, a); !strings.Contains(p.Note, "2 ") {
		t.Fatal(s)
	}
}
