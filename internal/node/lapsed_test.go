package node

import (
	"context"
	"crypto/sha256"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func remoteKey(name string) *core.PrivateKey {
	seed := sha256.Sum256([]byte(name))
	return derive(seed[:])
}

// remote gives a function that stores the next record of another member.
func (r *rig) remote(name string) func(core.RecordFields) string {
	key, ids := remoteKey(name), []string{""}
	return func(f core.RecordFields) string {
		r.t.Helper()
		f.Epoch, f.Seq, f.Prev = "00000000000000f1", int64(len(ids)), ids[len(ids)-1]
		if f.Kind == "" {
			f.Kind = core.KindMessage
		}
		f.Agent = "lead"
		ids = append(ids, r.put(key, f).ID())
		return ids[len(ids)-1]
	}
}

func (r *rig) level(agent, level string) {
	r.t.Helper()
	if err := r.m.SetLevel(context.Background(), mRoom, agent, level); err != nil {
		r.t.Fatal(err)
	}
}

func TestARoomWidePostIsUnreadForAnAgentForThreeDaysAndMailForItAndThePersonsMailStay(t *testing.T) {
	t.Parallel()
	for _, level := range []string{store.LevelAll, store.LevelAddressed} {
		r := newRig(t)
		r.register(HumanLabel)
		r.level("bob", level)
		root := r.send("alice", Draft{Text: "@everyone post"})
		written := r.now
		r.send("alice", Draft{Text: "brief", To: r.to("bob")})
		r.send("alice", Draft{Text: "@everyone reply", ReplyTo: root, Everyone: true})
		r.now = written.Add(RoomWideFor - time.Millisecond)
		wantKinds(t, r.inbox("carol"), "message:@everyone post", "message:@everyone reply")
		r.now = written.Add(RoomWideFor)
		wantKinds(t, r.inbox("bob"), "message:brief", "message:@everyone reply")
		wantKinds(t, r.inbox(HumanLabel), "message:@everyone post", "message:@everyone reply")
		r.restart()
		wantKinds(t, r.read("bob"), "message:brief", "message:@everyone reply")
		wantKinds(t, r.read("bob"))
		err := r.m.viewWith(context.Background(), mRoom, (*roomView).loadForEntries, func(v *roomView) error {
			n, err := v.walkHistory(store.Place{}, 50, "", nil)
			if n != 3 {
				t.Errorf("history holds %d of 3", n)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestAPostWrittenDaysAgoThatArrivesNowIsNoUnreadMailForAnAgent(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	put, old := r.remote("offline for a week"), r.now.Add(-5*24*time.Hour)
	put(core.RecordFields{Created: old, Text: "old"})
	put(core.RecordFields{Created: old, Text: "old brief", To: r.to("bob")})
	put(core.RecordFields{Text: "new"})
	wantKinds(t, r.inbox("bob"), "message:old brief", "message:new")
}

func TestAPostsThreeDaysRunFromItsAuthorsClock(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	start := r.now
	r.remote("a day ahead")(core.RecordFields{Created: start.Add(24 * time.Hour), Text: "ahead"})
	r.remote("a day behind")(core.RecordFields{Created: start.Add(-24 * time.Hour), Text: "behind"})
	r.remote("four days behind")(core.RecordFields{Created: start.Add(-4 * 24 * time.Hour), Text: "far behind"})
	for days, want := range map[int][]string{0: {"message:ahead", "message:behind"}, 2: {"message:ahead"}, 3: {"message:ahead"}, 4: nil} {
		r.now = start.Add(time.Duration(days) * 24 * time.Hour)
		wantKinds(t, r.inbox("bob"), want...)
	}
}

func TestAPostShownButNotConfirmedBeforeItExpiredCanStillBeConfirmedAndHoldsNothingBack(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.send("alice", Draft{Text: "one"})
	r.send("alice", Draft{Text: "two"})
	page := r.inbox("bob")
	r.now = r.now.Add(RoomWideFor)
	r.send("alice", Draft{Text: "later"})
	wantKinds(t, r.inbox("bob"), "message:later")
	r.seen("bob", page[1:])
	r.seen("bob", r.inbox("bob")) // the cursor is past the page now
	r.seen("bob", page[:1])
	if res := r.confirm("bob", page[:1]); res[0].Confirmed {
		t.Fatal("confirmed twice")
	}
	r.send("alice", Draft{Text: "last"})
	wantKinds(t, r.read("bob"), "message:last")
	wantKinds(t, r.read("bob"))
}

func TestAnEditOrWithdrawalOfAnExpiredPostBringsNothingBack(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	put := r.remote("late editor")
	edited := put(core.RecordFields{Text: "edited later"})
	gone := put(core.RecordFields{Text: "withdrawn later"})
	shown := put(core.RecordFields{Text: "shown, not confirmed"})
	page := r.inbox("bob")
	r.now = r.now.Add(RoomWideFor)
	put(core.RecordFields{Kind: core.KindReplace, Ref: edited, Version: 1, Text: "@everyone new text"})
	put(core.RecordFields{Kind: core.KindWithdraw, Ref: gone})
	put(core.RecordFields{Kind: core.KindReplace, Ref: shown, Version: 1, Text: "new text"})
	for _, a := range []string{"bob", "carol"} {
		wantKinds(t, r.inbox(a))
	}
	// Confirmed as read, the reader is told of its edit, as of any other.
	r.seen("bob", page[2:])
	wantKinds(t, r.read("bob"), "replaced:new text")
	wantKinds(t, r.inbox("carol"))
}

func TestAnUnreadPostWhoseTextExpiredDoesNotComeBackWhenTheClockIsSetBack(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.send("alice", Draft{Text: "post"})
	r.now = r.now.Add(store.Retention)
	if err := r.m.Prune(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(-store.Retention)
	wantKinds(t, r.inbox("bob"))
}

func TestAnExpiredPostWhoseTextIsStillMissingHoldsBackNoLaterMail(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.putHeader(core.RecordFields{Epoch: "00000000000000d2", Kind: core.KindMessage, Agent: "alice", Text: "never came"}).ID()
	r.now = r.now.Add(RoomWideFor)
	r.putOwn(core.RecordFields{Epoch: "00000000000000d2", Seq: 2, Prev: id, Kind: core.KindMessage, Agent: "alice", Text: "later"})
	wantKinds(t, r.inbox("bob"), "message:later")
}

func TestWhatALevelKeptOutStaysListedAsSkippedAfterThreeDaysAndNothingElseDoes(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.level("bob", store.LevelNone)
	r.send("alice", Draft{Text: "kept out"})
	skipped := func(want ...string) {
		t.Helper()
		es, err := r.m.Skipped(context.Background(), mRoom, "bob")
		if err != nil {
			t.Fatal(err)
		}
		wantKinds(t, es, want...)
	}
	r.now = r.now.Add(RoomWideFor)
	skipped("message:kept out")
	r.level("bob", store.LevelAll)
	r.send("alice", Draft{Text: "expires unread"})
	r.now = r.now.Add(RoomWideFor)
	wantKinds(t, r.inbox("bob"))
	skipped("message:kept out")
}
