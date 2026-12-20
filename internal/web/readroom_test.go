package web

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/node"
)

type readRoomSpec struct {
	ReadRoom   bool   `json:"readRoom"`
	Offscreen  bool   `json:"offscreen,omitempty"`
	FailSeenAt int    `json:"failSeenAt,omitempty"`
	RefuseSeen bool   `json:"refuseSeen,omitempty"`
	LoseSeen   string `json:"loseSeen,omitempty"`
}

type readRoomResult struct {
	Errors   []string `json:"errors"`
	ReadRoom struct {
		HiddenBefore     bool   `json:"hiddenBefore"`
		HeadBefore       string `json:"headBefore"`
		SeenBefore       int    `json:"seenBefore"`
		DisabledWhileRun bool   `json:"disabledWhileRunning"`
		Seen             []int  `json:"seen"`
		Outcome          string `json:"outcome"`
		HiddenAfter      bool   `json:"hiddenAfter"`
		HeadAfter        string `json:"headAfter"`
		DisabledAfter    bool   `json:"disabledAfter"`
	} `json:"readRoom"`
}

func readRoomEnv(t *testing.T, n int) (*env, string) {
	t.Helper()
	e, alice := setupFiles(t)
	for i := range n {
		if _, err := e.s.Send(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "bulk " + string(rune('a'+i%26))}); err != nil {
			t.Fatal(err)
		}
	}
	room := ""
	for _, r := range e.state(t).Status.Rooms {
		if r.Label == "team" {
			room = r.ID
		}
	}
	return e, room
}

func readRoomRun(t *testing.T, e *env, spec readRoomSpec) readRoomResult {
	t.Helper()
	spec.ReadRoom = true
	var got readRoomResult
	if err := json.Unmarshal([]byte(runHarness(t, e, spec, nil)), &got); err != nil {
		t.Fatalf("harness output: %v", err)
	}
	if len(got.Errors) > 0 {
		t.Errorf("errors: %v", got.Errors)
	}
	return got
}

func TestMarkRoomReadClearsMoreUnreadThanOneListHolds(t *testing.T) {
	t.Parallel()
	total := node.MaxInboxLimit + 30
	e, room := readRoomEnv(t, total)
	if st := e.roomState(t, room); st.Counts[room] != total || len(st.Unread) != node.MaxInboxLimit {
		t.Fatalf("before: count %d listed %d", st.Counts[room], len(st.Unread))
	}
	n := readRoomRun(t, e, readRoomSpec{Offscreen: true}).ReadRoom
	if n.HiddenBefore || !strings.HasPrefix(n.HeadBefore, "230 unread") {
		t.Errorf("before the press: hidden %v, head %q", n.HiddenBefore, n.HeadBefore)
	}
	if n.SeenBefore != 0 {
		t.Errorf("the page confirmed %d times by itself; the listed mail is not on screen", n.SeenBefore)
	}
	if !n.DisabledWhileRun {
		t.Error("the button stayed enabled while it ran")
	}
	if !slices.Equal(n.Seen, []int{node.MaxInboxLimit, 30}) {
		t.Errorf("seen calls carried %v entries, want two rounds %v", n.Seen, []int{node.MaxInboxLimit, 30})
	}
	if n.Outcome != "230 marked read." {
		t.Errorf("outcome %q", n.Outcome)
	}
	if !n.HiddenAfter {
		t.Errorf("after: hidden %v", n.HiddenAfter)
	}
	if st := e.roomState(t, room); st.Counts[room] != 0 || len(st.Unread) != 0 {
		t.Errorf("after: count %d listed %d", st.Counts[room], len(st.Unread))
	}
}

func TestMarkRoomReadStopsAndSaysSoWhenARoundFails(t *testing.T) {
	t.Parallel()
	e, room := readRoomEnv(t, node.MaxInboxLimit+30)
	n := readRoomRun(t, e, readRoomSpec{Offscreen: true, FailSeenAt: 2}).ReadRoom
	if !strings.HasPrefix(n.Outcome, "200 marked read. Stopped: disk full.") || !strings.HasSuffix(n.Outcome, "30 still unread.") {
		t.Errorf("outcome %q", n.Outcome)
	}
	if n.HiddenAfter {
		t.Error("the button went away while mail is still unread")
	}
	if st := e.roomState(t, room); st.Counts[room] != 30 {
		t.Errorf("count %d, want the 30 of the failed round", st.Counts[room])
	}
}

func TestMarkRoomReadDoesNotLoopWhenNothingIsConfirmed(t *testing.T) {
	t.Parallel()
	e, room := readRoomEnv(t, node.MaxInboxLimit+30)
	n := readRoomRun(t, e, readRoomSpec{Offscreen: true, RefuseSeen: true}).ReadRoom
	if !slices.Equal(n.Seen, []int{node.MaxInboxLimit}) {
		t.Errorf("seen calls %v, want one", n.Seen)
	}
	if !strings.HasPrefix(n.Outcome, "0 marked read. Stopped: the daemon confirmed none of the next 200.") {
		t.Errorf("outcome %q", n.Outcome)
	}
	if st := e.roomState(t, room); st.Counts[room] != node.MaxInboxLimit+30 {
		t.Errorf("count %d", st.Counts[room])
	}
}

func TestMarkRoomReadReportsWhatIsLeftFromTheDaemonWhenAResponseIsLost(t *testing.T) {
	t.Parallel()
	e, room := readRoomEnv(t, node.MaxInboxLimit+30)
	n := readRoomRun(t, e, readRoomSpec{Offscreen: true, LoseSeen: "after"}).ReadRoom
	if !strings.Contains(n.Outcome, "Stopped: network down.") || !strings.HasSuffix(n.Outcome, "30 still unread.") {
		t.Errorf("outcome %q: the 200 committed before the response was lost must not count as unread", n.Outcome)
	}
	if st := e.roomState(t, room); st.Counts[room] != 30 {
		t.Errorf("count %d", st.Counts[room])
	}
}
