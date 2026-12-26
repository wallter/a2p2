package mcpshim

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// A session that began with an older program still has the old tool list, so an
// argument that is gone must say where it went and do nothing.
func TestAnArgumentThatIsGoneSaysWhatReplacedItAndChangesNothing(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connect(t, c, "alice")
	for args, want := range map[string]string{
		`{"level":"none"}`:  `"level" moved to whoami: call whoami {"level":"none"} (add "room" for one room)`,
		`{"level":"mute"}`:  `"level" moved to whoami: call whoami {"level":"all"} (add "room" for one room)`,
		`{"limit":2}`:       `"limit" is gone: set "recent"`,
		`{"first":["x"]}`:   `"first" is gone: filter with "from"`,
		`{"max_bytes":900}`: `"max_bytes" is gone: leave it out`,
	} {
		var in map[string]any
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			t.Fatal(err)
		}
		if r := refusal(t, a, "inbox", in); r.Code != node.ErrorInvalid || !strings.Contains(r.Error, want) {
			t.Errorf("%s: %q lacks %q", args, r.Error, want)
		}
	}
	if s := ok(t, a, "whoami", nil); !strings.Contains(s, `"level":"addressed"`) {
		t.Fatalf("a refused call changed the level: %s", s)
	}
}

func TestWhoamiSetsTheLevelAndShowsIt(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	createRoom(t, c, "team")
	a := connect(t, c, "alice")
	s := ok(t, a, "whoami", map[string]any{"level": "all", "room": "team"})
	if !strings.Contains(s, `{"room_label":"local","level":"addressed"`) || !strings.Contains(s, `{"room_label":"team","level":"all"`) {
		t.Fatal(s)
	}
	// A room at none with nothing unread is quiet, and is still shown to the call that set it.
	if s = ok(t, a, "whoami", map[string]any{"level": "none"}); strings.Count(s, `"level":"none"`) != 2 {
		t.Fatal(s)
	}
	for args, want := range map[string]map[string]any{
		"level is all, addressed or none": {"level": "some"},
		"room goes with level":            {"room": "team"},
		"level cannot be blank":           {"level": " "},
	} {
		if r := refusal(t, a, "whoami", want); !strings.Contains(r.Error, args) {
			t.Errorf("%v: %s", want, r.Error)
		}
	}
}

func TestResultsNameRoomsByLabelAndCarryNoLongIDs(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	createRoom(t, c, "team")
	a := connect(t, c, "alice")
	bob := newWriter(t, c, "bob")
	bob.send(localapi.SendReq{Text: "@everyone hello", Room: "team"})
	for _, x := range []struct {
		tool string
		args map[string]any
	}{
		{"whoami", nil}, {"inbox", nil}, {"peers", nil}, {"send", map[string]any{"text": "@everyone x", "room": "team"}},
		{"ask_human", map[string]any{"question": "ok?"}}, {"inbox", map[string]any{"recent": 3, "room": "team"}},
		{"inbox", map[string]any{"peek": true}},
	} {
		s := ok(t, a, x.tool, x.args)
		if strings.Contains(s, `"r_`) || longHex.MatchString(s) || strings.Contains(s, `"answer_from"`) || strings.Contains(s, `"human":`) {
			t.Errorf("%s %v: %s", x.tool, x.args, s)
		}
	}
	if s := ok(t, a, "inbox", map[string]any{"recent": 1, "room": "team"}); strings.Contains(s, `"rooms"`) {
		t.Errorf("the inbox repeats the rooms of its messages: %s", s)
	}
}

func TestTwoRoomsWithOneLabelAreToldApartInWhoami(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	createRoom(t, c, "team")
	createRoom(t, c, "Team")
	s := ok(t, connect(t, c, "alice"), "whoami", map[string]any{"level": "addressed"})
	var w struct {
		Rooms []struct {
			Label string `json:"room_label"`
		}
	}
	if err := json.Unmarshal([]byte(s), &w); err != nil || len(w.Rooms) != 3 {
		t.Fatal(err, s)
	}
	for _, r := range w.Rooms[1:] {
		if !strings.Contains(r.Label, "#") {
			t.Fatalf("two rooms that read alike: %s", s)
		}
	}
}

func TestSendToEveryoneReachesAgentsAtTheDefaultLevel(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a, b := connect(t, c, "alice"), connect(t, c, "bob")
	agentID(t, b)
	s := ok(t, a, "send", map[string]any{"text": "build is green", "to": []string{"everyone"}})
	if !strings.Contains(s, `@everyone`) || strings.Contains(s, "do not see") {
		t.Fatal(s)
	}
	if in := ok(t, b, "inbox", nil); !strings.Contains(in, `"text":"@everyone build is green"`) {
		t.Fatal(in)
	}
	// Text that already has the mark stays as written.
	if s = ok(t, a, "send", map[string]any{"text": "@Everyone: done", "to": []string{"everyone"}}); strings.Contains(s, "note") {
		t.Fatal(s)
	}
}

func TestAnEntryLargerThanTheDefaultPageComesWithoutAskingForMore(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	a := connectAll(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	id := bob.send(localapi.SendReq{Text: strings.Repeat("\u200b", 2600)}) // written \u{200b}: about 23,000 bytes
	bob.send(localapi.SendReq{Text: "next"})
	s := ok(t, a, "inbox", nil)
	var p page
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Messages) != 1 || p.Messages[0].ID != id || p.Messages[0].TextCut != "" || p.More != 1 {
		t.Fatalf("%d bytes: %.300s", len(s), s)
	}
}

var longHex = regexp.MustCompile(`[0-9a-f]{40}`)
