package mcpshim

import (
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// [D76] inbox answers one view per call; options a view would ignore are
// refused rather than dropped, and a refusal keeps the call's seen token.
func TestInboxRefusesConflictingViewsAndIgnoredOptions(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	bob.send(localapiSend("one"))
	p, _ := readHeld(t, a, "")
	for name, tc := range map[string]struct {
		args map[string]any
		want string
	}{
		"small budget with fetch":         {map[string]any{"fetch": strings.Repeat("a", 96), "max_bytes": 1}, "omit max_bytes with fetch"},
		"small budget with history":       {map[string]any{"recent": 1, "max_bytes": 1}, "0 or at least 512"},
		"peek with thread":                {map[string]any{"peek": true, "thread": "0123456789ab"}, "separate views"},
		"peek with recent":                {map[string]any{"peek": true, "recent": 3}, "separate views"},
		"peek with skipped":               {map[string]any{"peek": true, "skipped": true}, "separate views"},
		"thread with recent":              {map[string]any{"thread": "0123456789ab", "recent": 3}, "separate views"},
		"thread with skipped":             {map[string]any{"thread": "0123456789ab", "skipped": true}, "separate views"},
		"thread with limit":               {map[string]any{"thread": "0123456789ab", "limit": 1}, "omit limit with thread"},
		"thread with wait":                {map[string]any{"thread": "0123456789ab", "wait_seconds": 5}, "a2p2 inbox --as LABEL --thread ID --wait SECONDS"},
		"peek with limit":                 {map[string]any{"peek": true, "limit": 1}, "omit limit with peek"},
		"peek with wait":                  {map[string]any{"peek": true, "wait_seconds": 5}, "omit wait_seconds with peek"},
		"recent with limit":               {map[string]any{"recent": 3, "limit": 1}, "Set recent to the number"},
		"skipped with wait":               {map[string]any{"skipped": true, "wait_seconds": 5}, "omit wait_seconds for history"},
		"fetch with limit":                {map[string]any{"fetch": strings.Repeat("a", 64), "limit": 1}, "fetch accepts only room, wait_seconds and seen"},
		"seen with thread wait and limit": {map[string]any{"seen": p.Seen, "thread": "0123456789ab", "wait_seconds": 1, "limit": 1}, "omit limit and wait_seconds with thread"},
		"seen with capped view":           {map[string]any{"seen": p.Seen, "recent": 1, "max_bytes": 1000}, "separate call"},
		"seen, peek and thread":           {map[string]any{"seen": p.Seen, "peek": true, "thread": "0123456789ab"}, "separate views"},
	} {
		args := map[string]any{}
		for k, v := range tc.args {
			args[k] = v
		}
		s, isErr := call(t, a, "inbox", args)
		if !isErr || !strings.Contains(s, tc.want) {
			t.Errorf("%s: err=%v %s", name, isErr, s)
		}
	}
	// None of the refusals used up the token.
	if q, _ := readHeld(t, a, p.Seen); q.Confirmed != 1 {
		t.Fatalf("the token after refused calls: %+v", q)
	}
}

// The combinations that were valid stay valid.
func TestInboxValidViewCombinationsStillWork(t *testing.T) {
	c := startDaemon(t)
	a := connect(t, c, "alice")
	agentID(t, a)
	bob := newWriter(t, c, "bob")
	id := bob.send(localapiSend("one"))
	for _, args := range []map[string]any{
		{"recent": 3, "skipped": true},
		{"recent": 3},
		{"skipped": true},
		{"peek": true},
		{"peek": true, "level": "all"},
		{"thread": id},
		{"thread": id, "after": id},
		{"thread": id, "level": "all"},
		{"limit": 1, "wait_seconds": 1},
		{"limit": 1, "wait_seconds": 1, "max_bytes": 1000},
	} {
		if s, isErr := call(t, a, "inbox", args); isErr {
			t.Errorf("%v refused: %s", args, s)
		}
	}
}

func localapiSend(text string) localapi.SendReq { return localapi.SendReq{Text: text} }

// A thread ID determines its room. Refuse a second selector before
// consuming a token or applying a level to the supplied room.
func TestThreadRoomConflictPreservesPageAndLevel(t *testing.T) {
	c := startDaemon(t)
	reader := connect(t, c, "reader")
	agentID(t, reader)
	writer := newWriter(t, c, "writer")
	id := writer.send(localapiSend("review this"))
	page, _ := readHeld(t, reader, "")
	if page.Seen == "" {
		t.Fatal("missing page token")
	}
	for _, args := range []map[string]any{
		{"thread": id, "room": "missing", "seen": page.Seen},
		{"thread": id, "room": "missing", "max_bytes": 1200},
		{"thread": id, "room": "local", "level": "none", "seen": page.Seen},
	} {
		r := refusal(t, reader, "inbox", args)
		if r.Code != node.ErrorInvalid || r.Retryable || !strings.Contains(r.Error, "room") || !strings.Contains(r.Error, "thread") {
			t.Errorf("expected room and thread conflict, got %+v", r)
		}
	}
	rooms := parseLevels(t, ok(t, reader, "whoami", nil)).Rooms
	if len(rooms) != 1 || rooms[0].Level != "all" || rooms[0].Unread != 1 {
		t.Fatalf("refusal changed the inbox: %+v", rooms)
	}
	if next, _ := readHeld(t, reader, page.Seen); next.Confirmed != 1 {
		t.Fatal("the refusal consumed the previous token")
	}
}
