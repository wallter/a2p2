package mcpshim

import (
	"encoding/json"
	"strings"
	"testing"
)

type levelsResult struct {
	MarkedSeen bool   `json:"marked_seen"`
	Seen       string `json:"seen"`
	Unread     int    `json:"unread"`
	Rooms      []struct {
		Room   string `json:"room_label"`
		Level  string `json:"level"`
		Unread int    `json:"unread"`
	} `json:"rooms"`
	First []struct {
		ID   string `json:"id"`
		Line string `json:"line"`
	} `json:"first_lines"`
	Levels []struct {
		Room  string `json:"room_label"`
		Level string `json:"level"`
	} `json:"levels"`
	Messages []struct {
		Text string `json:"text"`
	} `json:"messages"`
}

func parseLevels(t *testing.T, s string) levelsResult {
	t.Helper()
	var r levelsResult
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		t.Fatalf("%v: %s", err, s)
	}
	return r
}

func TestAnAgentControlsItsLevelAndReadsCheaplyThroughTheTools(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connect(t, c, "bob")
	agentID(t, a)
	bob := agentID(t, b)
	r := parseLevels(t, ok(t, b, "inbox", map[string]any{"level": "addressed"}))
	if len(r.Levels) != 1 || r.Levels[0].Level != "addressed" || r.Levels[0].Room != "local" {
		t.Fatalf("set level: %+v", r)
	}
	ok(t, a, "send", map[string]any{"text": "room-wide"})
	ok(t, a, "send", map[string]any{"text": "for you\nmore", "to": []string{bob}})
	w := parseLevels(t, ok(t, b, "whoami", nil))
	if len(w.Rooms) != 1 || w.Rooms[0].Level != "addressed" || w.Rooms[0].Unread != 1 {
		t.Fatalf("whoami: %+v", w)
	}
	for i := 0; i < 2; i++ {
		p := parseLevels(t, ok(t, b, "inbox", map[string]any{"peek": true}))
		if p.MarkedSeen || p.Unread != 1 || len(p.Rooms) != 1 || p.Rooms[0].Unread != 1 || len(p.First) != 1 || p.First[0].Line != "for you" {
			t.Fatalf("peek: %+v", p)
		}
	}
	s := parseLevels(t, ok(t, b, "inbox", map[string]any{"skipped": true}))
	if s.MarkedSeen || len(s.Messages) != 1 || s.Messages[0].Text != "room-wide" {
		t.Fatalf("skipped: %+v", s)
	}
	in := parseLevels(t, ok(t, b, "inbox", nil))
	if in.Seen == "" || len(in.Messages) != 1 || in.Messages[0].Text != "for you\nmore" {
		t.Fatalf("inbox: %+v", in)
	}
	if s := parseLevels(t, ok(t, b, "inbox", map[string]any{"skipped": true})); len(s.Messages) != 1 {
		t.Fatalf("skipped after reading the inbox: %+v", s)
	}
	if out, isErr := call(t, b, "inbox", map[string]any{"level": "some"}); !isErr {
		t.Fatalf("a level that is not one was accepted: %s", out)
	}
}

func TestNewMCPAgentDefaultsToAddressedAndWhoamiExplainsIt(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connect(t, c, "bob")
	agentID(t, a)
	bob := agentID(t, b)
	raw := ok(t, b, "whoami", nil)
	var who struct {
		Note  string `json:"note"`
		Rooms []struct {
			Room  string `json:"room_label"`
			Level string `json:"level"`
		} `json:"rooms"`
	}
	if err := json.Unmarshal([]byte(raw), &who); err != nil {
		t.Fatal(err)
	}
	if len(who.Rooms) != 1 || who.Rooms[0].Level != "addressed" {
		t.Fatalf("new agent default level: %s", raw)
	}
	if !strings.Contains(who.Note, `inbox {"level":"all"}`) || !strings.Contains(who.Note, "a2p2 level --as bob --all-rooms all") {
		t.Fatalf("whoami note missing level hint: %s", raw)
	}
	ok(t, a, "send", map[string]any{"text": "room chatter"})
	direct := ok(t, a, "send", map[string]any{"text": "for bob", "to": []string{bob}})
	if got := parseLevels(t, ok(t, b, "inbox", nil)); len(got.Messages) != 1 || got.Messages[0].Text != "for bob" {
		t.Fatalf("default addressed inbox: %+v (direct=%s)", got, direct)
	}
	if sk := parseLevels(t, ok(t, b, "inbox", map[string]any{"skipped": true})); len(sk.Messages) != 1 || sk.Messages[0].Text != "room chatter" {
		t.Fatalf("skipped room chatter: %+v", sk)
	}
	ok(t, b, "inbox", map[string]any{"level": "all"})
	afterAll := ok(t, b, "whoami", nil)
	if strings.Contains(afterAll, "Rooms at addressed") {
		t.Fatalf("whoami kept addressed hint after switching to all: %s", afterAll)
	}

	c2 := startDaemon(t)
	sender, carol := connect(t, c2, "sender"), connect(t, c2, "carol")
	ok(t, carol, "peers", nil)
	ok(t, sender, "send", map[string]any{"text": "unmarked post for room"})
	emptyRaw := ok(t, carol, "inbox", nil)
	var empty struct {
		Messages []any  `json:"messages"`
		Note     string `json:"note"`
	}
	if err := json.Unmarshal([]byte(emptyRaw), &empty); err != nil {
		t.Fatal(err)
	}
	if len(empty.Messages) != 0 || !strings.Contains(empty.Note, "local") || !strings.Contains(empty.Note, "addressed") || !strings.Contains(empty.Note, `inbox {"level":"all"}`) {
		t.Fatalf("plain empty inbox without whoami did not explain level: %s", emptyRaw)
	}
	if second := ok(t, carol, "inbox", nil); second != `{"messages":[]}` {
		t.Fatalf("repeated quiet empty inbox should stay compact, got: %s", second)
	}
	ok(t, carol, "inbox", map[string]any{"level": "all"})
	ok(t, sender, "send", map[string]any{"text": "now visible to carol"})
	if got := parseLevels(t, ok(t, carol, "inbox", nil)); len(got.Messages) != 1 || got.Messages[0].Text != "now visible to carol" {
		t.Fatalf("after switching to all: %+v", got)
	}

	dave := connect(t, c2, "dave")
	ok(t, dave, "peers", nil)
	ok(t, sender, "send", map[string]any{"text": "post after dave joined"})
	firstEmpty := ok(t, dave, "inbox", nil)
	if !strings.Contains(firstEmpty, "dave is new here;") {
		t.Fatalf("expected earlier history tip first: %s", firstEmpty)
	}
	secondEmpty := ok(t, dave, "inbox", nil)
	var second struct {
		Note string `json:"note"`
	}
	if err := json.Unmarshal([]byte(secondEmpty), &second); err != nil || !strings.Contains(second.Note, "addressed") || !strings.Contains(second.Note, `inbox {"level":"all"}`) {
		t.Fatalf("expected fallthrough to level filter hint after earlier tip: %s (%v)", secondEmpty, err)
	}
	if thirdEmpty := ok(t, dave, "inbox", nil); thirdEmpty != `{"messages":[]}` {
		t.Fatalf("expected compact empty inbox after both tips shown, got: %s", thirdEmpty)
	}
}

func TestARoomPostWithoutEveryoneSaysWhoDoesNotGetIt(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connect(t, c, "bob")
	agentID(t, a)
	bob := agentID(t, b)
	const hint = "Agents at the default level do not see it: start it with @everyone, or address them by name."
	for args, want := range map[*map[string]any]bool{
		{"text": "room-wide"}: true,
		{"text": "room-wide, named", "to": []string{"everyone"}}: true,
		{"text": "@everyone all of you"}:                         false,
		{"text": "for you", "to": []string{bob}}:                 false,
	} {
		if got := ok(t, a, "send", *args); strings.Contains(got, hint) != want {
			t.Fatalf("%v: %s", *args, got)
		}
	}
}
