package mcpshim

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

type capped struct {
	page
	Note string `json:"note"`
}

func readCapped(t *testing.T, cs *mcp.ClientSession, args map[string]any) (capped, string) {
	t.Helper()
	s := ok(t, cs, "inbox", args)
	var p capped
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		t.Fatalf("%v: %s", err, s)
	}
	if strings.Count(s, `"note":`) > 1 {
		t.Fatalf("more than one note: %s", s)
	}
	return p, s
}

func claudeSession(t *testing.T, c *localapi.Client, label, limit string) *mcp.ClientSession {
	t.Helper()
	t.Setenv(envClaudeLimit, limit)
	setLevelAll(t, c, harnessClaude, label)
	cs := connectAs(t, c, harnessClaude, label)
	agentID(t, cs)
	return cs
}

func TestTheInlineCapFollowsClaudeCodesOutputLimit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		harness, env string
		cap          int
		floored      bool
	}{
		{"claude", "", 24000, false},
		{"claude", "8000", 7000, false},
		{"claude", " 8000 ", 7000, false},
		{"claude", "25000", 24000, false},
		{"claude", "100000", 24000, false},
		{"claude", "99999999999999999999999", 24000, false},
		{"claude", "garbage", 24000, false},
		{"claude", "8000tokens", 7000, false},
		{"claude", "8000.5", 7000, false},
		{"claude", "8e3", 7000, false},
		{"claude", "+8000", 7000, false},
		{"claude", "0x1f40", 7000, false},
		{"claude", ".8e4", 7000, false},
		{"claude", "1.5e4", 14000, false},
		{"claude", "0.5", 512, true},
		{"claude", "0", 24000, false},
		{"claude", "-5", 24000, false},
		{"claude", "-8e3", 24000, false},
		{"claude", "Infinity", 24000, false},
		{"claude", "NaN", 24000, false},
		{"claude", "  ", 24000, false},
		{"claude", "1512", 512, false},
		{"claude", "1511", 512, true},
		{"claude", "1", 512, true},
		{"codex", "8000", 0, false},
		{"mcp", "8000", 0, false},
		{"agy", "", 9500, false},
		{"agy", "8000", 9500, false},
		{"test", "", 0, false},
	} {
		cap, floored := inlineCap(c.harness, func(k string) string {
			if k != envClaudeLimit {
				t.Fatalf("read %s", k)
			}
			return c.env
		})
		if cap != c.cap || floored != c.floored {
			t.Errorf("%s %q: cap %d floored %v, want %d %v", c.harness, c.env, cap, floored, c.cap, c.floored)
		}
	}

	if n := noteBytes(overNote); n >= 1000 {
		t.Fatalf("the over-the-cap note takes %d bytes", n)
	}
}

func TestUnderClaudeCodeARequestAboveTheCapIsReadAtTheCapAndALowCapLowersTheDefault(t *testing.T) {
	for _, c := range []struct {
		env          string
		cap, deflt   int
		aboveTheCaps []int
	}{
		{"", 24000, node.DefaultInboxBytes, []int{24001, 32000, 40000, 1 << 30}},
		{"8000", 7000, 7000, []int{7001, 18000, 32000, 40000}},
	} {
		t.Run("limit="+c.env, func(t *testing.T) {
			cl := startDaemon(t)
			bob := newWriter(t, cl, "bob")
			a := claudeSession(t, cl, "alice", c.env)
			for i := 0; i < 120; i++ {
				bob.send(localapi.SendReq{Text: fmt.Sprintf("m%03d %s", i, strings.Repeat("y", 1000))})
			}
			left := 120
			p, s := readCapped(t, a, nil)
			if len(s) > c.deflt || len(s) < c.deflt-1500 || p.Note != "" {
				t.Fatalf("default: %d bytes, note %q", len(s), p.Note)
			}
			left -= len(p.Messages)
			if p.More != left || unread(t, a) != left {
				t.Fatalf("default: more %d, unread %d, want %d", p.More, unread(t, a), left)
			}
			for _, max := range c.aboveTheCaps {
				p, s := readCapped(t, a, map[string]any{"max_bytes": max})
				if len(s) > c.cap || len(s) < c.cap-1500 || p.Note != capNote(c.cap) {
					t.Fatalf("max_bytes %d: %d bytes, note %q", max, len(s), p.Note)
				}
				left -= len(p.Messages)
				if p.More != left || unread(t, a) != left {
					t.Fatalf("max_bytes %d: more %d, unread %d, want %d", max, p.More, unread(t, a), left)
				}
			}

			if p, s := readCapped(t, a, map[string]any{"max_bytes": c.cap}); len(s) > c.cap || p.Note != "" {
				t.Fatalf("at the cap: %d bytes, note %q", len(s), p.Note)
			}
		})
	}
}

// readWhole does what the hint of a cut message says, so that the next page
// goes on after it.
func readWhole(t *testing.T, cs *mcp.ClientSession, id, cut string) {
	t.Helper()
	if cut != "" {
		ok(t, cs, "inbox", map[string]any{"thread": id})
	}
}

func TestUnderClaudeCodeNoNoteTakesAResultOverTheCapNearTheFloor(t *testing.T) {
	for _, c := range []struct {
		env string
		cap int
	}{{"700", 512}, {"1512", 512}, {"1550", 550}, {"1593", 593}, {"1594", 594}, {"8000", 7000}} {
		t.Run("limit="+c.env, func(t *testing.T) {
			cl := startDaemon(t)
			bob := newWriter(t, cl, "bob")
			a := claudeSession(t, cl, "alice", c.env)
			if cap, _ := inlineCap(harnessClaude, func(string) string { return c.env }); cap != c.cap {
				t.Fatalf("cap %d, want %d", cap, c.cap)
			}
			var sent, got []string
			for i := 0; i < 6; i++ {
				sent = append(sent, bob.send(localapi.SendReq{Text: fmt.Sprintf("m%d %s", i, strings.Repeat("z", []int{1, 30, 300}[i%3]))}))
			}
			for i := 0; i < 20 && len(got) < len(sent); i++ {
				for _, args := range []map[string]any{nil, {"max_bytes": c.cap + 1}, {"max_bytes": 40000}} {
					s := ok(t, a, "inbox", args)
					var p capped
					if err := json.Unmarshal([]byte(s), &p); err != nil {
						t.Fatal(err)
					}
					if len(s) > c.cap {
						if len(p.Messages) != 1 || p.Messages[0].Text != "" || p.Messages[0].TextCut == "" || len(s) > node.MaxInboxBytes {
							t.Fatalf("%v: %d bytes over the cap %d: %s", args, len(s), c.cap, s)
						}
					}
					for _, m := range p.Messages {
						got = append(got, m.ID)
						readWhole(t, a, m.ID, m.TextCut)
					}
				}
			}
			if !slices.Equal(got, sent) {
				t.Fatalf("read %d of %d", len(got), len(sent))
			}
			for _, args := range []map[string]any{nil, {"max_bytes": 40000}} {
				if _, s := readCapped(t, a, args); len(s) > c.cap {
					t.Fatalf("an empty read of %d bytes over the cap %d", len(s), c.cap)
				}
			}
		})
	}
}

func hiddenText(n int) string { return strings.Repeat("\u200b", n) }

func TestUnderClaudeCodeAnEntryThatFitsTheCeilingButNotTheCapComesCutAtTheCap(t *testing.T) {
	cl := startDaemon(t)
	bob := newWriter(t, cl, "bob")
	a := claudeSession(t, cl, "alice", "")
	big := bob.send(localapi.SendReq{Text: hiddenText(3000)})
	bob.send(localapi.SendReq{Text: "after it"})
	ref := refusal(t, a, "inbox", nil)
	if ref.Code != node.ErrorTooLarge || !strings.Contains(ref.Error, "max_bytes 24000 to read it with its text cut") {
		t.Fatalf("default: refusal %+v", ref)
	}
	if n := unread(t, a); n != 2 {
		t.Fatalf("%d unread after a refusal, want 2", n)
	}
	p, s := readCapped(t, a, map[string]any{"max_bytes": 40000})
	if len(s) > 24000 || len(p.Messages) != 1 || p.Messages[0].ID != big || p.Messages[0].TextCut == "" || p.Messages[0].Text == "" || p.More != 1 || p.Note != capNote(24000) {
		t.Fatalf("at the cap: %d bytes: %+v", len(s), p)
	}
	if n := unread(t, a); n != 2 {
		t.Fatalf("%d unread after a cut page, want 2", n)
	}

	b := claudeSession(t, cl, "carol", "8000")
	ctrl := controlText()
	id := bob.send(localapi.SendReq{Text: ctrl})
	shown, _ := json.Marshal(display.EscapeDisplayText(ctrl))
	if len(shown) <= 18000 {
		t.Fatalf("the control text renders to %d bytes only", len(shown))
	}
	p, s = readCapped(t, b, nil)
	for len(p.Messages) > 0 && p.Messages[0].ID != id {
		p, s = readCapped(t, b, nil)
	}
	if len(s) > 7000 || len(p.Messages) != 1 || p.Messages[0].TextCut == "" {
		t.Fatalf("control text at a cap of 7,000: %d bytes: %+v", len(s), p)
	}
	t.Logf("control text: %d bytes sent, %d rendered; result %d", len(ctrl), len(shown), len(s))
}

func controlText() string {
	var b strings.Builder
	for i := 0; ; i++ {
		c := []string{"\x01", "\x02", "\x1b", "\"", "\\", "\x7f", "\x0b", "\x1f"}[i%8]
		next := b.String() + c
		if j, _ := json.Marshal(next); len(j) > core16K-64 {
			return b.String()
		}
		b.WriteString(c)
	}
}

const core16K = 16384

func TestUnderClaudeCodeAnEntryWhoseFieldsPassTheCapIsStillDeliveredAlone(t *testing.T) {
	cl := startDaemon(t)
	bob := newWriter(t, cl, "bob")
	a := claudeSession(t, cl, "alice", "2500")
	_, machine, _ := strings.Cut(agentID(t, a), "@")
	var many []string
	for i := 0; i < 23; i++ {
		many = append(many, fmt.Sprintf("%s%02d@%s", strings.Repeat("w", 40), i, machine))
	}
	r := rand.New(rand.NewPCG(74, 1))
	var sent []string
	wide := ""
	for i := 0; i < 40; i++ {
		req := localapi.SendReq{Text: textOf(r, i, []int{1, 80, 400, 2000}[r.IntN(4)])}
		if i == 17 {
			req = localapi.SendReq{Text: "to many", To: append([]string{agentID(t, a)}, many...)}
		}
		id := bob.send(req)
		if i == 17 {
			wide = id
		}
		sent = append(sent, id)
	}
	var got []string
	over := false
	for calls := 0; calls < 400; calls++ {
		s, isErr := call(t, a, "inbox", map[string]any{"max_bytes": []int{0, 512, 1500, 1501, 40000}[r.IntN(5)]})
		if isErr {
			var ref localapi.Refusal
			if json.Unmarshal([]byte(s), &ref); ref.Code != node.ErrorTooLarge {
				t.Fatalf("refusal %s", s)
			}

			s = ok(t, a, "inbox", map[string]any{"max_bytes": 1500})
		}
		var p capped
		if err := json.Unmarshal([]byte(s), &p); err != nil {
			t.Fatal(err)
		}
		if len(s) > 1500 {
			if len(p.Messages) != 1 || p.Messages[0].ID != wide || p.Messages[0].Text != "" || p.Messages[0].TextCut == "" || p.Note != overNote || len(s) > node.MaxInboxBytes {
				t.Fatalf("a result of %d bytes over the cap: %s", len(s), s)
			}
			over = true
		}
		for _, m := range p.Messages {
			got = append(got, m.ID)
			readWhole(t, a, m.ID, m.TextCut)
		}
		if n := unread(t, a); n != p.More {
			t.Fatalf("%d unread, more %d", n, p.More)
		}
		if p.More == 0 {
			break
		}
	}
	if !slices.Equal(got, sent) || !over {
		t.Fatalf("read %d of %d; the wide entry came over the cap: %v", len(got), len(sent), over)
	}
}

func TestUnderClaudeCodeBelowTheFloorEveryEntryIsStillDelivered(t *testing.T) {
	cl := startDaemon(t)
	bob := newWriter(t, cl, "bob")
	a := claudeSession(t, cl, "alice", "1000")
	var sent []string
	for i := 0; i < 5; i++ {
		sent = append(sent, bob.send(localapi.SendReq{Text: fmt.Sprintf("m%d %s", i, strings.Repeat("z", 300))}))
	}
	for i, id := range sent {
		p, s := readCapped(t, a, nil)
		if len(p.Messages) != 1 || p.Messages[0].ID != id || p.Messages[0].TextCut == "" ||
			len(s) > node.MinInboxBytes || p.Note != "" || p.More != len(sent)-i-1 {
			t.Fatalf("entry %d: %s", i, s)
		}
		readWhole(t, a, id, p.Messages[0].TextCut)
	}
}

func TestUnderClaudeCodeNoResultOfTheWorstTextExceedsTheCapInBytes(t *testing.T) {
	cl := startDaemon(t)
	bob := newWriter(t, cl, "bob")
	a := claudeSession(t, cl, "alice", "")
	r := rand.New(rand.NewPCG(74, 2))
	worst := []func(int) string{
		hiddenText,
		func(n int) string { return strings.Repeat("\x7f", n) },
		func(n int) string { return strings.Repeat("\"\\", n/2) },
		func(n int) string { return strings.Repeat("\x1b[31m\u202e", n/8) },
		func(n int) string { return strings.Repeat("!#%&*+-/<=>?@^_|~", n/17) },
		func(n int) string { return strings.Repeat("😀\u200d👩", n/11) },
		func(int) string { return controlText() },
	}
	var sent []string
	for i := 0; i < 45; i++ {
		n := []int{40, 900, 2700, 5400}[r.IntN(4)]
		text := worst[r.IntN(len(worst))](n)
		if j, _ := json.Marshal(text); len(j) > core16K-64 {
			text = text[:len(text)/4]
		}
		sent = append(sent, bob.send(localapi.SendReq{Text: fmt.Sprint(i) + text}))
	}
	var got []string
	maxSeen := 0
	for calls := 0; calls < 400 && len(got) < len(sent); calls++ {
		budget := []int{0, 24000, 40000, node.MinInboxBytes + r.IntN(40000)}[r.IntN(4)]
		before := unread(t, a)
		s, isErr := call(t, a, "inbox", map[string]any{"max_bytes": budget})
		if isErr {
			if !strings.Contains(s, node.ErrorTooLarge) {
				t.Fatalf("max %d: %s", budget, s)
			}
			if n := unread(t, a); n != before {
				t.Fatalf("a refusal changed unread from %d to %d", before, n)
			}
			continue
		}
		if len(s) > 24000 {
			t.Fatalf("max_bytes %d: result is %d bytes, over the cap", budget, len(s))
		}
		maxSeen = max(maxSeen, len(s))
		var p capped
		if err := json.Unmarshal([]byte(s), &p); err != nil {
			t.Fatal(err)
		}
		for _, m := range p.Messages {
			got = append(got, m.ID)
			readWhole(t, a, m.ID, m.TextCut)
		}
		if n := unread(t, a); n != p.More || n != before-len(p.Messages) {
			t.Fatalf("unread %d after a page of %d from %d, more %d", n, len(p.Messages), before, p.More)
		}
	}
	if !slices.Equal(got, sent) {
		t.Fatalf("read %d of %d", len(got), len(sent))
	}
	t.Logf("largest result %d bytes", maxSeen)
}

func TestAntigravityResultsStayUnderItsOutputLimit(t *testing.T) {
	t.Parallel()
	cl := startDaemon(t)
	bob := newWriter(t, cl, "bob")
	setLevelAll(t, cl, "agy", "alice")
	a := connectAs(t, cl, "agy", "alice")
	agentID(t, a)
	for i := 0; i < 80; i++ {
		bob.send(localapi.SendReq{Text: strings.Repeat("y", 1000)})
	}
	left := 80
	for _, args := range []map[string]any{nil, {"max_bytes": 18000}, {"max_bytes": 32000}} {
		p, s := readCapped(t, a, args)
		if len(s) > 10240 || len(p.Messages) == 0 {
			t.Fatalf("%v: %d bytes, %d messages", args, len(s), len(p.Messages))
		}
		left -= len(p.Messages)
		if p.More != left || args != nil && p.Note != capNote(9500) {
			t.Fatalf("%v: more %d, want %d; note %q", args, p.More, left, p.Note)
		}
	}
}

func TestAnotherHarnessKeepsTodaysSizesWhateverTheClaudeCodeLimit(t *testing.T) {
	for _, h := range []string{"codex", "mcp"} {
		t.Run(h, func(t *testing.T) {
			cl := startDaemon(t)
			bob := newWriter(t, cl, "bob")
			t.Setenv(envClaudeLimit, "2000")
			setLevelAll(t, cl, h, "alice")
			a := connectAs(t, cl, h, "alice")
			agentID(t, a)
			for i := 0; i < 80; i++ {
				bob.send(localapi.SendReq{Text: strings.Repeat("y", 1000)})
			}
			p, s := readCapped(t, a, nil)
			if len(s) > node.DefaultInboxBytes || len(s) < node.DefaultInboxBytes-1500 || p.Note != "" {
				t.Fatalf("default: %d bytes, note %q", len(s), p.Note)
			}
			p, s = readCapped(t, a, map[string]any{"max_bytes": 40000})
			if len(s) > node.MaxInboxBytes || len(s) < node.MaxInboxBytes-1500 || p.Note != ceilingNote {
				t.Fatalf("above the ceiling: %d bytes, note %q", len(s), p.Note)
			}
		})
	}
}

func TestAnInboxErrorDoesNotEchoALongInputWhole(t *testing.T) {
	cl := startDaemon(t)
	a := claudeSession(t, cl, "alice", "")
	for _, args := range []map[string]any{{"room": strings.Repeat("r", 40000)}, {"room": strings.Repeat("r", 40000), "peek": true}} {
		s, isErr := call(t, a, "inbox", args)
		if !isErr || len(s) > 600 || !strings.Contains(s, "more bytes") {
			t.Fatalf("%d bytes: %.300s", len(s), s)
		}
	}
}

func TestUnderClaudeCodeAnEntryArrivingDuringALevelReadsWaitComesWhole(t *testing.T) {
	cl := startDaemon(t)
	for i := 0; i < 8; i++ {
		createRoom(t, cl, fmt.Sprintf("room-with-a-long-label-%d", i))
	}
	bob := newWriter(t, cl, "bob")
	a := claudeSession(t, cl, "alice", "2500")
	alice := agentID(t, a)
	text := strings.Repeat("v", 700)

	done := make(chan string, 1)
	go func() {
		deadline := time.Now().Add(10 * time.Second)
		for {
			var st localapi.Status
			if err := cl.Call(context.Background(), "status", nil, &st); err != nil {
				t.Error(err)
				done <- ""
				return
			}
			if slices.ContainsFunc(st.Levels, func(l store.AgentLevel) bool { return l.Agent == alice && l.Level == "addressed" }) {
				break
			}
			if time.Now().After(deadline) {
				t.Error("the inbox call never set its level")
				done <- ""
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		done <- bob.send(localapi.SendReq{Text: text, To: []string{alice}})
	}()
	p, s := readCapped(t, a, map[string]any{"level": "addressed", "wait_seconds": 5})
	id := <-done
	if len(p.Messages) != 1 || p.Messages[0].ID != id || p.Messages[0].Text != text || p.Messages[0].TextCut != "" || len(p.Levels) != 0 || len(s) > 1500 {
		t.Fatalf("%d bytes: %s", len(s), s)
	}
	if p.Note != "" && p.Note != levelsNotNote {
		t.Fatalf("note %q", p.Note)
	}
	t.Logf("%d bytes, note %q", len(s), p.Note)
	lv := parseLevels(t, ok(t, a, "inbox", map[string]any{"peek": true, "level": "addressed"}))
	if len(lv.Levels) == 0 || lv.Levels[0].Level != "addressed" {
		t.Fatalf("levels %+v", lv.Levels)
	}
}

func TestCapNoteNeverDisplacesAWholeMessage(t *testing.T) {
	c := startDaemon(t)
	a := claudeSession(t, c, "alice", "8000")
	bob := newWriter(t, c, "bob")
	const cap = 7000
	text := strings.Repeat("x", 6610)
	id := bob.send(localapi.SendReq{Text: text})
	p, raw := readCapped(t, a, map[string]any{"max_bytes": cap + 1})
	if len(raw) > cap || len(raw)+noteBytes(capNote(cap)) <= cap || p.Note != "" ||
		len(p.Messages) != 1 || p.Messages[0].ID != id || p.Messages[0].Text != text {
		t.Fatalf("expected the whole message with no room for the note, got %d bytes, note %q", len(raw), p.Note)
	}
}
