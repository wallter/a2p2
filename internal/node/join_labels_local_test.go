package node

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/wire"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func TestJoinOfARoomLabelledLocalOrWithControlsIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	a, b := newLNode(t, "a", clock), newLNode(t, "b", clock)
	jn := newJoinNet()
	jn.serve(a)
	for _, label := range []string{LocalLabel, "Local", " local", "ops\u202e\x1b[2K", "ops\u200b", "ops\nfine", "op\u200cs"} {
		room := a.create(label)
		_, err := b.joiner(jn).JoinPreview(ctx, a.invite(room, RoleMember, false))
		if err == nil || !strings.Contains(err.Error(), "cannot be joined here") {
			t.Fatalf("%q: preview %v", label, err)
		}
	}

	room := a.create(LocalLabel)
	tok := mustToken(t, a.invite(room, RoleMember, false))
	var server string
	j := b.joiner(jn)
	rp, an, err := j.call(ctx, tok.Addrs, fingerprintCheck(tok, &server), wire.JoinRequest{Op: wire.JoinOpen, Invite: secretHash(tok.Secret), Proof: j.proof(tok)})
	if err != nil {
		t.Fatal(err)
	}
	p, err := answerPreview(rp, an, server)
	if err != nil {
		t.Fatal(err)
	}
	h := secretHash(tok.Secret)
	if _, _, err := b.st.AddJoin(ctx, store.Join{Invite: h, Room: p.Room, Label: p.Label, CreateID: p.Create, Role: p.Role,
		History: p.History, Admin: p.Admin, Addrs: tok.Addrs, Expires: p.Expires, Created: *clock}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := j.call(ctx, tok.Addrs, func(string) error { return nil },
		wire.JoinRequest{Op: wire.JoinAccept, Invite: secretHash(tok.Secret), Proof: j.proof(tok), Terms: p.ID}); err != nil {
		t.Fatal(err)
	}
	a.confirm(a.onlyRequest(room).ID)
	got := b.resume(j, time.Minute)
	if len(got) != 1 || got[0].State != wire.JoinStateRefused || !strings.Contains(got[0].Reason, "reads as local") {
		t.Fatalf("outcome %+v", got)
	}
	if _, held, _ := b.st.RoomGen(ctx, room); held {
		t.Fatal("the room labelled local is held")
	}

	for _, label := range []string{"équipe \U0001F469\u200d\U0001F4BB \u2764\ufe0f", "\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645", "\u0915\u094d\u200d\u0937"} {
		room = a.create(label)
		joinRoom(t, jn, a, b, room, RoleMember, false)
		if info, err := b.r.Info(ctx, room); err != nil || info.Label != label {
			t.Fatalf("%q: info %+v %v", label, info, err)
		}
	}
}

func TestStoredRoomLabelledLocalStillOpensAndIsNotShownAsTheLocalRoom(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	y := newLNode(t, "y", clock)
	room := y.create(LocalLabel)
	e := newSurf(t)
	y.r.mu.Lock()
	rl := y.r.rooms[room]
	create := rl.ents[rl.createID].Wire()
	y.r.mu.Unlock()
	if _, err := e.s.r.PinRoom(ctx, create); err != nil {
		t.Fatal(err)
	}
	e.restart()
	if qs := e.s.r.Quarantined(); len(qs) != 0 {
		t.Fatalf("set aside: %+v", qs)
	}
	if _, err := e.s.r.State(room); err != nil {
		t.Fatalf("the room does not load: %v", err)
	}
	if lr, err := e.st.LogRoom(ctx, room); err != nil || lr.Label != LocalLabel {
		t.Fatalf("stored label %q %v: it must stay as signed", lr.Label, err)
	}
	if id, err := e.s.ResolveRoom(ctx, LocalLabel); err != nil || id != e.s.local {
		t.Fatalf("local resolves to %q %v, want this machine's local room %q", id, err, e.s.local)
	}
	shown, err := e.s.roomLabel(ctx, room)
	if err != nil || shown != LocalLabel+"#"+roomTag(room) {
		t.Fatalf("shown label %q %v", shown, err)
	}
	if id, err := e.s.ResolveRoom(ctx, room); err != nil || id != room {
		t.Fatalf("by id: %q %v", id, err)
	}
	info, err := e.s.r.Info(ctx, room)
	if err != nil || info.Label != shown {
		t.Fatalf("info label %q %v", info.Label, err)
	}
	if local, _ := e.s.roomLabel(ctx, e.s.local); local != LocalLabel {
		t.Fatalf("the local room is shown as %q", local)
	}
}

func TestLegacyRoomLabelledLocalIsShownWithItsIdEverywhere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	net := newMemNet()
	y := newPNode(t, net, "y", newLNode(t, "y", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	room := y.create(LocalLabel)
	y.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, y.lnode)
	s, err := OpenSurface(ctx, b.m, b.r, SurfaceOpts{Name: "b", Book: addrbook.NewBook()})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := s.Register(ctx, "test", "bob", "/work/bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Levels(ctx, ag.ID, "", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	y.register("yan")
	y.send(room, "yan", "from the other machine")
	b.mustPull(room, y, PullOpts{})
	shown := s.r.ShownLabel(room, LocalLabel)
	if shown != LocalLabel+"#"+roomTag(room) {
		t.Fatalf("shown %q", shown)
	}

	u, err := s.Unread(ctx, ag.ID, "", true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rc := range u.Rooms {
		if rc.Room == room {
			found = true
			if rc.Label != shown {
				t.Fatalf("unread labels the room %q", rc.Label)
			}
		} else if rc.Room != s.local && rc.Label == LocalLabel {
			t.Fatalf("unread: %+v", rc)
		}
	}
	if !found || len(u.First) == 0 {
		t.Fatalf("no unread mail from the room: %+v", u)
	}
	ls, err := s.Levels(ctx, ag.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range ls {
		if l.Room != s.local && display.LabelKey(l.Label) == LocalLabel {
			t.Fatalf("levels: %+v", ls)
		}
	}

	y.change(room, Change{Kind: core.EntryAdmin, Target: b.id})
	b.mustPull(room, y, PullOpts{})
	q := b.propose(room, Change{Kind: core.EntryAdd, Target: fakeNode(77), Name: "zed"})
	v, err := s.Describe(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if v.RoomLabel != shown || !strings.Contains(v.Text, room) {
		t.Fatalf("describe: %q %q", v.RoomLabel, v.Text)
	}
	as, err := s.r.Alerts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(as, func(a Alert) bool { return a.ID == q.ID }); i < 0 || as[i].Text != v.Text {
		t.Fatalf("alerts %+v, describe %q", as, v.Text)
	}
	if c, err := s.Confirm(ctx, q.ID, true, true, "", v.Text); err != nil || c.State != store.RequestApproved {
		t.Fatalf("approve the text shown: %+v %v", c, err)
	}

	jn := newJoinNet()
	jn.serve(y.lnode)
	_, err = b.joiner(jn).JoinPreview(ctx, y.invite(room, RoleMember, false))
	if err == nil || !strings.Contains(err.Error(), "reads as local") {
		t.Fatalf("preview of the held room: %v", err)
	}
}

func TestARoomLabelledLocalFromElsewhereIsShownOneWayEverywhere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clock := lclock()
	net := newMemNet()
	y := newPNode(t, net, "y", newLNode(t, "y", clock))
	b := newPNode(t, net, "b", newLNode(t, "b", clock))
	room := y.create(LocalLabel)
	y.change(room, Change{Kind: core.EntryAdd, Target: b.id, Name: "bee", History: true})
	b.pin(room, y.lnode)
	s, err := OpenSurface(ctx, b.m, b.r, SurfaceOpts{Name: "b", Book: addrbook.NewBook()})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := s.Register(ctx, "test", "bob", "/work/bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Levels(ctx, ag.ID, "", store.LevelAll); err != nil {
		t.Fatal(err)
	}
	y.register("yan")
	y.send(room, "yan", "from the other machine")
	b.mustPull(room, y, PullOpts{})

	want := LocalLabel + "#" + roomTag(room)
	rs, err := s.RoomList(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		switch {
		case r.ID == room && r.Label != want:
			t.Fatalf("room list labels the room %q, want %q", r.Label, want)
		case r.ID != s.local && display.LabelKey(r.Label) == LocalLabel:
			t.Fatalf("room list shows %s as local", r.ID)
		}
	}
	v, err := s.Inbox(ctx, ag.ID, want, InboxOpts{Limit: 10})
	if err != nil {
		t.Fatalf("the label shown does not name the room: %v", err)
	}
	if len(v.Entries) == 0 {
		t.Fatal("no entries")
	}
	for _, e := range v.Entries {
		if e.Room != room || e.RoomLabel != want {
			t.Fatalf("entry in %s labelled %q", e.Room, e.RoomLabel)
		}
	}
	if id, err := s.ResolveRoom(ctx, LocalLabel); err != nil || id != s.local {
		t.Fatalf("local resolves to %s, %v", id, err)
	}
	if got := s.r.ShownLabel(room, LocalLabel); got != want {
		t.Fatalf("ShownLabel %q", got)
	}
	y.change(room, Change{Kind: core.EntryAdmin, Target: b.id})
	b.mustPull(room, y, PullOpts{})
	q := b.propose(room, Change{Kind: core.EntryAdd, Target: fakeNode(78), Name: "zed"})
	d, err := s.Describe(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if d.RoomLabel != want || !strings.Contains(d.Text, want) {
		t.Fatalf("describe: %q %q", d.RoomLabel, d.Text)
	}
}
