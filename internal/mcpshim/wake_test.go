package mcpshim

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func TestWhoamiSaysHowToWaitForMailPerHarness(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	for _, h := range []string{"claude", "codex", "agy", "opencode", "hermes", "pi", ""} {
		cs := connectAs(t, c, h, "api work")
		var who map[string]any
		if err := json.Unmarshal([]byte(ok(t, cs, "whoami", nil)), &who); err != nil {
			t.Fatal(err)
		}
		id, _ := who["agent"].(string)
		label, _, found := strings.Cut(id, "@")
		if !found || label != "api-work" {
			t.Fatalf("%q registered as %q", h, id)
		}
		wake, present := who["wake"]
		how, _ := wake.(string)
		if note, _ := who["note"].(string); !strings.Contains(note, "Peer-supplied") {
			t.Errorf("%q: note %q", h, note)
		}
		if len(how) > 180 {
			t.Errorf("%q: wake hint is %d bytes for a short label", h, len(how))
		}
		switch h {
		case "agy", "claude":
			if !strings.Contains(how, "`a2p2 wait --as api-work` in the background") || !strings.Contains(how, "run it again, which marks that read") {
				t.Errorf("%q: wake %q", h, how)
			}
			if h == "agy" && (!strings.Contains(how, "Mail alone does not wake") || !strings.Contains(how, "agy continues")) {
				t.Errorf("%q: how agy is woken is not said %q", h, how)
			}
		case "codex", "hermes", "opencode", "pi":
			if how != "Mail does not wake this session. Call inbox between steps." {
				t.Errorf("%q: wake %q", h, how)
			}
		default:
			if present {
				t.Errorf("%q: unexpected wake %q", h, how)
			}
		}
	}
}

func TestWhoamiReflectsOnlyThisAgentsOpenWait(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	createRoom(t, c, "team")
	a := connectAs(t, c, "agy", "reader")
	b := connectAs(t, c, "claude", "other")
	id := agentID(t, a)
	agentID(t, b)
	ok(t, b, "send", map[string]any{"text": "ordinary mail", "to": []string{id}})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q := localapi.MailReq{InboxReq: localapi.InboxReq{Agent: id, Room: "local", First: []string{"ready"}, WaitMS: 60000}}
	done := make(chan error, 1)
	go func() { done <- c.Call(ctx, "wait", q, nil) }()
	var who struct {
		Note      string `json:"note"`
		Listening bool   `json:"listening"`
		Wake      string `json:"wake"`
		Rooms     []struct {
			Unread int    `json:"unread"`
			Wait   string `json:"wait"`
		} `json:"rooms"`
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if err := json.Unmarshal([]byte(ok(t, a, "whoami", nil)), &who); err != nil {
			t.Fatal(err)
		}
		if who.Listening {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never saw the open wait")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(who.Wake, "filtered") || !strings.Contains(who.Wake, "--from") || !strings.Contains(who.Note, "Call inbox now") || strings.Contains(who.Wake, "a2p2 wait") || strings.Contains(who.Wake, "--room") || len(who.Rooms) != 1 || who.Rooms[0].Unread != 1 || who.Rooms[0].Wait != "filtered" {
		t.Fatalf("during wait: %+v", who)
	}
	ok(t, b, "send", map[string]any{"room": "team", "text": "private team mail", "to": []string{id}})
	if mixed := ok(t, a, "whoami", nil); !strings.Contains(mixed, "--room") || !strings.Contains(mixed, "--first") || strings.Contains(mixed, "private team mail") {
		t.Fatalf("mixed scopes: %s", mixed)
	}
	if other := ok(t, b, "whoami", nil); strings.Contains(other, `"wait":`) || strings.Contains(other, "\"listening\"") || !strings.Contains(other, "a2p2 wait --as other") {
		t.Fatalf("other agent: %s", other)
	}
	ok(t, b, "send", map[string]any{"text": "ready now", "to": []string{id}})
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("matching mail did not release the wait")
	}
	if after := ok(t, a, "whoami", nil); strings.Contains(after, `"wait":`) || strings.Contains(after, "\"listening\"") || !strings.Contains(after, "a2p2 wait --as reader") || !strings.Contains(after, "Call inbox now") {
		t.Fatalf("after wait: %s", after)
	}
}

func TestWakeHintChecksUnreadAndFiltersInTheSameRoom(t *testing.T) {
	t.Parallel()
	st := node.AgentIdentity{Listening: true, Rooms: []node.IdentityRoom{
		{Wait: "filtered"}, {Wait: "unfiltered", Unread: 2}, {Unread: 1},
	}}
	for _, harness := range []string{"codex", "claude", "agy", "hermes"} {
		for _, n := range []int{0, 1, 2, 3} {
			view := st
			view.Rooms = st.Rooms[:n]
			hint := wakeHint(harness, "reader@12345678", view)
			if strings.Contains(hint, "--from") || !strings.Contains(hint, "Avoid duplicate waits") || strings.Contains(hint, "a2p2 wait") {
				t.Fatalf("%s with %d rooms: %q", harness, n, hint)
			}
		}
	}
}

func TestWhoamiPromptsForPreviouslyReportedUnreadMail(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	createRoom(t, c, "team")
	a := connectAs(t, c, "", "reader")
	id := agentID(t, a)
	b := connectAs(t, c, "claude", "writer")
	ok(t, b, "send", map[string]any{"room": "team", "text": "pending", "to": []string{id}})
	q := localapi.MailReq{InboxReq: localapi.InboxReq{Agent: id, Room: "team"}, Signal: true}
	signal := func() localapi.MailResp {
		t.Helper()
		var r localapi.MailResp
		if err := c.Call(t.Context(), "wait", q, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	first := signal()
	if first.Unread != 1 {
		t.Fatalf("first signal: %+v", first)
	}
	if err := c.Call(t.Context(), "reported", localapi.ReportedReq{Agent: id, Entries: first.Signal, Signal: true}, nil); err != nil {
		t.Fatal(err)
	}
	if again := signal(); again.Unread != 0 {
		t.Fatalf("duplicate signal: %+v", again)
	}
	check := func(pending bool) {
		t.Helper()
		raw := ok(t, a, "whoami", nil)
		if strings.Contains(raw, "Call inbox now.") != pending {
			t.Fatalf("pending=%v: %s", pending, raw)
		}
	}
	check(true)
	if page, raw := readHeld(t, a); len(page.Messages) != 1 {
		t.Fatal(raw)
	}
	check(false)
}

func TestWakeHintChecksRoomOnlyWithEvidenceOfAnotherWait(t *testing.T) {
	t.Parallel()
	quiet := node.IdentityRoom{Wait: "unfiltered"}
	pending := node.IdentityRoom{Unread: 1}
	filtered := node.IdentityRoom{Unread: 1, Wait: "filtered"}
	for _, tc := range []struct {
		name                   string
		rooms                  []node.IdentityRoom
		room, filters, unknown bool
	}{
		{"plain wait or older daemon", []node.IdentityRoom{pending}, false, false, true},
		{"other room", []node.IdentityRoom{pending, quiet}, true, false, false},
		{"quiet filtered", []node.IdentityRoom{{Wait: "filtered"}}, false, false, false},
		{"quiet elsewhere", []node.IdentityRoom{quiet, {}}, false, false, false},
		{"both", []node.IdentityRoom{filtered, pending}, true, true, false},
		{"both reversed", []node.IdentityRoom{pending, filtered}, true, true, false},
		{"covered", []node.IdentityRoom{{Wait: "unfiltered", Unread: 1}}, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, h := range []string{"codex", "claude", "agy", "hermes"} {
				hint := wakeHint(h, "reader@12345678", node.AgentIdentity{Listening: true, Rooms: tc.rooms})
				if !tc.room && !tc.filters && !strings.Contains(hint, "Check inbox between steps") {
					t.Errorf("%s: missing inbox guidance %q", h, hint)
				}
				if !tc.unknown && strings.Contains(hint, "Another session") {
					t.Errorf("%s: unexpected ownership warning %q", h, hint)
				}
				if strings.Contains(hint, "scope unknown") != tc.unknown {
					t.Errorf("%s: unexpected scope hint %q", h, hint)
				}
				if strings.Contains(hint, "--room") != tc.room || strings.Contains(hint, "--from") != tc.filters || strings.Contains(hint, "--first") != tc.filters || !strings.Contains(hint, "Avoid duplicate waits") || len(hint) > 120 {
					t.Errorf("%s: %q", h, hint)
				}
			}
		})
	}
}

func TestWakeHintDistinguishesSubscriptionFromWaitFilters(t *testing.T) {
	t.Parallel()
	muted := node.IdentityRoom{Wait: "unfiltered", Level: "none"}
	for _, tc := range []struct {
		room node.IdentityRoom
		want bool
	}{
		{muted, true},
		{node.IdentityRoom{Wait: "unfiltered", Level: "none", Unread: 1}, true},
		{node.IdentityRoom{Wait: "filtered", Level: "none"}, true},
		{node.IdentityRoom{Level: "none"}, false},
		{node.IdentityRoom{Wait: "filtered", Level: "none", Unread: 1}, false},
		{node.IdentityRoom{Wait: "unfiltered", Level: "addressed"}, false},
	} {
		for _, h := range []string{"codex", "claude", "agy", "hermes"} {
			v := node.AgentIdentity{Listening: true, Rooms: []node.IdentityRoom{{Wait: "unfiltered"}, tc.room}}
			hint := wakeHint(h, "reader@12345678", v)
			if strings.Contains(hint, "skipped") != tc.want || !strings.Contains(hint, "Avoid duplicate waits") || len(hint) > 120 {
				t.Errorf("%s %+v: %s", h, tc.room, hint)
			}
		}
	}
	for _, r := range []node.IdentityRoom{{Unread: 1}, {Unread: 1, Wait: "filtered"}} {
		hint := wakeHint("codex", "reader@12345678", node.AgentIdentity{Listening: true, Rooms: []node.IdentityRoom{muted, r}})
		if strings.Contains(hint, "skipped") || !strings.Contains(hint, "Check --") {
			t.Errorf("unread mail should take priority: %q", hint)
		}
	}
}

func TestWhoamiPointsToSkippedBeforeStartingAWaitAtNone(t *testing.T) {
	t.Parallel()
	c := startDaemon(t)
	createRoom(t, c, "team")
	a := connectAs(t, c, "agy", "reader")
	b := connectAs(t, c, "claude", "writer")
	id := agentID(t, a)
	ok(t, a, "whoami", map[string]any{"level": "none"})
	sent := idOf(t, ok(t, b, "send", map[string]any{"text": "for later", "to": []string{id}}))
	raw := ok(t, a, "whoami", nil)
	if strings.Contains(raw, "a2p2 wait") || !strings.Contains(raw, "skipped") || strings.Contains(raw, "for later") {
		t.Fatalf("all rooms at none: %s", raw)
	}
	if ids := entryIDs(t, ok(t, a, "inbox", map[string]any{"skipped": true})); len(ids) != 1 || ids[0] != sent {
		t.Fatalf("skipped: %v, want %s", ids, sent)
	}
	ok(t, a, "whoami", map[string]any{"room": "team", "level": "addressed"})
	if raw := ok(t, a, "whoami", nil); !strings.Contains(raw, "a2p2 wait --as reader") {
		t.Fatalf("one room accepts addressed messages: %s", raw)
	}
}

func TestWakeHintRequiresKnownLevelsBeforeOmittingWait(t *testing.T) {
	t.Parallel()
	muted := node.IdentityRoom{Level: "none"}
	for _, h := range []string{"agy", "claude"} {
		for _, rooms := range [][]node.IdentityRoom{nil, {muted, {}}, {{Level: "all"}, muted}} {
			if hint := wakeHint(h, "reader@12345678", node.AgentIdentity{Rooms: rooms}); !strings.Contains(hint, "a2p2 wait") {
				t.Errorf("%s %+v: %q", h, rooms, hint)
			}
		}
		v := node.AgentIdentity{Rooms: []node.IdentityRoom{muted, {Level: "none", Unread: 1}}}
		if hint := wakeHint(h, "reader@12345678", v); !strings.Contains(hint, `{"skipped":true}`) || !strings.Contains(hint, "unread") || strings.Contains(hint, "a2p2 wait") {
			t.Errorf("%s: %q", h, hint)
		}
	}
}

func TestCodexWhoamiDistinguishesInstalledHookFromLiveListener(t *testing.T) {
	t.Parallel()
	sh := newShim(startDaemon(t), "codex", "reader", "/work/reader")
	sh.hookWakes = func() (bool, string) { return true, "" }
	cs := serveTest(t, sh.server("v0"))
	got := ok(t, cs, "whoami", nil)
	for _, want := range []string{"after a turn", "/hooks", "Check inbox between steps", "Start no"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, `"listening":true`) {
		t.Fatalf("installation alone is not a running listener: %s", got)
	}
}

func TestWhoamiAsksForNoWaitWhereTheHookWakesTheSession(t *testing.T) {
	t.Parallel()
	sh := newShim(startDaemon(t), "claude", "reader", "/work/reader")
	on := true
	sh.hookWakes = func() (bool, string) { return on, "" }
	cs := serveTest(t, sh.server("v0"))
	if who := ok(t, cs, "whoami", nil); !strings.Contains(who, "Addressed mail wakes this session") || strings.Contains(who, "in the background") {
		t.Fatalf("whoami: %s", who)
	}
	register := func(cwd string) {
		t.Helper()
		if err := sh.c.Call(t.Context(), "register", localapi.RegisterReq{Harness: "claude", Label: "other", Cwd: cwd}, nil); err != nil {
			t.Fatal(err)
		}
	}
	register("/work/reader")
	if who := ok(t, cs, "whoami", nil); strings.Contains(who, "wakes this session") || !strings.Contains(who, "in the background") {
		t.Fatalf("the hook cannot tell which of two agents this session is: %s", who)
	}
	register("/work/elsewhere")
	on = false
	if who := ok(t, cs, "whoami", nil); strings.Contains(who, "wakes this session") {
		t.Fatalf("turned off meanwhile: %s", who)
	}
	on = true
	ok(t, cs, "whoami", map[string]any{"level": "none"})
	if who := ok(t, cs, "whoami", nil); strings.Contains(who, "wakes this session") {
		t.Fatalf("no room wakes at level none: %s", who)
	}
}

func TestWhoamiNamesTheSettingThatKeepsMailFromWakingTheSession(t *testing.T) {
	t.Parallel()
	sh := newShim(startDaemon(t), "opencode", "reader", "/work/reader")
	sh.hookWakes = func() (bool, string) { return false, "NOTE." }
	if who := ok(t, serveTest(t, sh.server("v0")), "whoami", nil); !strings.Contains(who, `"wake":"NOTE. Call inbox between steps."`) {
		t.Fatal(who)
	}
}

func TestWhoamiDoesNotSayThatAHookKnownOnlyByTheLabelWakesThisSession(t *testing.T) {
	t.Parallel()
	open := node.AgentIdentity{Listening: true, Listener: &node.Listener{State: node.ListenerOpen, Kind: node.ListenHook},
		Rooms: []node.IdentityRoom{{Level: "addressed"}}}
	hint := wakeHint("claude", "reader@12345678", open)
	if strings.Contains(hint, "this session") || !strings.Contains(hint, "wake hook waits for this agent's mail") || !strings.Contains(hint, "Start no") {
		t.Fatal(hint)
	}
}
