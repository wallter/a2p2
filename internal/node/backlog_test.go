package node

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

const day = 24 * time.Hour

// profile registers an agent with its profile, as the local API does.
func profile(t *testing.T, m *Machine, label, level string) {
	t.Helper()
	if _, _, err := m.register(context.Background(), store.Agent{ID: core.AgentID(label, m.ID), Label: label, Harness: "claude"}, level); err != nil {
		t.Fatal(err)
	}
}

func remoteKey(name string) *core.PrivateKey {
	seed := sha256.Sum256([]byte(name))
	return derive(seed[:])
}

func history(t *testing.T, r *rig) int {
	t.Helper()
	n := 0
	err := r.m.viewWith(context.Background(), mRoom, (*roomView).loadForEntries, func(v *roomView) (err error) {
		n, err = v.walkHistory(store.Place{}, 50, "", nil)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// lateMail stores what another member wrote days before, as a pull after a
// week offline does: a room-wide post, a brief to w1, a reply to everyone, and
// a post from now.
func lateMail(r *rig, name string) {
	peer := remoteKey(name)
	old := r.now.Add(-5 * day)
	ids := []string{""}
	put := func(f core.RecordFields) {
		f.Epoch, f.Seq, f.Prev = "00000000000000f1", int64(len(ids)), ids[len(ids)-1]
		f.Kind, f.Agent = core.KindMessage, "lead"
		ids = append(ids, r.put(peer, f).ID())
	}
	put(core.RecordFields{Created: old, Text: "@everyone old"})
	put(core.RecordFields{Created: old, Text: "old brief", To: []core.Addressee{{Node: r.m.ID, Agent: "w1"}}})
	put(core.RecordFields{Created: old, Text: "@everyone old reply", Parent: ids[1], Thread: ids[1]})
	put(core.RecordFields{Created: r.now, Text: "@everyone new"})
}

func TestARoomWidePostFromBeforeAnAgentsRegistrationThatArrivesLaterIsNotUnreadForItButItsBriefAndReplyAre(t *testing.T) {
	t.Parallel()
	for _, level := range []string{store.LevelAll, store.LevelAddressed} {
		r := newRig(t)
		profile(t, r.m, "w1", level)
		lateMail(r, "late peer")
		wantKinds(t, r.inbox("w1"), "message:old brief", "message:@everyone old reply", "message:@everyone new")
		r.restart()
		profile(t, r.m, "w1", level)
		wantKinds(t, r.read("w1"), "message:old brief", "message:@everyone old reply", "message:@everyone new")
		wantKinds(t, r.read("w1"))
		if n := history(t, r); n != 4 {
			t.Fatalf("history holds %d of 4", n)
		}
	}
}

func TestLateRoomWidePostsStayUnreadForThePersonAndForAnAgentThatWasThereThen(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.now = r.now.Add(-10 * day)
	profile(t, r.m, "early", store.LevelAll)
	r.now = r.now.Add(10 * day)
	profile(t, r.m, HumanLabel, store.LevelAll)
	lateMail(r, "late peer")
	for _, a := range []string{"early", HumanLabel} {
		wantKinds(t, r.inbox(a), "message:@everyone old", "message:@everyone old reply", "message:@everyone new")
	}
}

func TestAnAgentFromBeforeTheBacklogRuleKeepsTheUnreadMailItHad(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	profile(t, r.m, "w0", store.LevelAll)
	r.st.Close()
	db, err := sql.Open("sqlite", store.FileURI(r.path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM meta`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r.open()
	profile(t, r.m, "w1", store.LevelAll)
	r.restart()
	lateMail(r, "late peer")
	wantKinds(t, r.inbox("w0"), "message:@everyone old", "message:@everyone old reply", "message:@everyone new")
	wantKinds(t, r.inbox("w1"), "message:old brief", "message:@everyone old reply", "message:@everyone new")
}

func TestAPostByAClockAnHourBehindIsStillUnreadForAnAgentRegisteredJustBeforeIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	profile(t, r.m, "w1", store.LevelAll)
	r.put(remoteKey("slow"), core.RecordFields{Epoch: "00000000000000f1", Kind: core.KindMessage, Agent: "lead",
		Created: r.now.Add(-BacklogSlack), Text: "slow clock"})
	r.put(remoteKey("slower"), core.RecordFields{Epoch: "00000000000000f1", Kind: core.KindMessage, Agent: "lead",
		Created: r.now.Add(-BacklogSlack - time.Millisecond), Text: "old"})
	wantKinds(t, r.inbox("w1"), "message:slow clock")
}

func TestARaisedLevelDoesNotBringOldRoomWidePostsBack(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := context.Background()
	profile(t, r.m, "w1", store.LevelNone)
	lateMail(r, "late peer")
	if err := r.m.SetLevel(ctx, mRoom, "w1", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	wantKinds(t, r.inbox("w1"))
	es, err := r.m.Skipped(ctx, mRoom, "w1")
	if err != nil {
		t.Fatal(err)
	}
	wantKinds(t, es, "message:old brief", "message:@everyone old reply", "message:@everyone new")
}

func TestARestoredHomeKeepsAnAgentsFirstRegistration(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.now = r.now.Add(-10 * day)
	profile(t, r.m, "w1", store.LevelAll)
	r.st.Close()
	old := filepath.Join(t.TempDir(), "old.db")
	copyDB(t, r.path, old)
	r.now = r.now.Add(10 * day)
	r.open()
	profile(t, r.m, "w2", store.LevelAll)
	r.st.Close()
	copyDB(t, old, r.path)
	r.open()
	// w1 was there when the post was written; w2 registers again, as new.
	profile(t, r.m, "w1", store.LevelAll)
	profile(t, r.m, "w2", store.LevelAll)
	lateMail(r, "late peer")
	wantKinds(t, r.inbox("w1"), "message:@everyone old", "message:old brief", "message:@everyone old reply", "message:@everyone new")
	wantKinds(t, r.inbox("w2"), "message:@everyone old reply", "message:@everyone new")
}

func TestInARoomJoinedLaterOrAgainPostsFromBeforeTheJoinAreNotUnreadForAgentsHere(t *testing.T) {
	t.Parallel()
	clock := lclock()
	a, b, c := newLNode(t, "a", clock), newLNode(t, "b", clock), newLNode(t, "c", clock)
	profile(t, b.m, "w1", store.LevelAll)
	profile(t, b.m, HumanLabel, store.LevelAll)
	c.register("carol")
	jn := newJoinNet()
	jn.serve(a)
	room := a.create("team")
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "sea", History: true})
	c.pin(room, a)
	c.pull(room, a)
	if _, err := c.m.SetLevels(context.Background(), []string{room}, "carol", store.LevelAll, false); err != nil {
		t.Fatal(err)
	}
	join := func() {
		t.Helper()
		j := b.joiner(jn)
		tok := a.invite(room, RoleMember, true)
		b.preview(j, tok)
		b.accept(j, tok, 2*time.Minute)
		a.confirm(a.onlyRequest(room).ID)
		wantOutcome(t, b.resume(j, time.Minute), JoinStateSigned, "")
		if err := b.m.SetLevel(context.Background(), room, "w1", store.LevelAll); err != nil {
			t.Fatal(err)
		}
	}
	fetch := func() {
		t.Helper()
		for _, r := range c.records(room) {
			if _, ok := b.held(room, r.ID()); !ok && b.take(r) != store.OutcomeStored {
				t.Fatal("not stored")
			}
		}
	}
	// a never held what c wrote offline, so no frontier says it is old.
	c.send(room, "carol", "before the join")
	*clock = clock.Add(3 * day)
	join()
	c.send(room, "carol", "after the join")
	fetch()
	wantKinds(t, b.inbox(room, "w1"), "message:after the join")
	wantKinds(t, b.inbox(room, HumanLabel), "message:before the join", "message:after the join")

	if err := b.r.Leave(context.Background(), room); err != nil {
		t.Fatal(err)
	}
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	*clock = clock.Add(3 * day)
	join()
	c.send(room, "carol", "after the second join")
	fetch()
	wantKinds(t, b.inbox(room, "w1"), "message:after the second join")
}
