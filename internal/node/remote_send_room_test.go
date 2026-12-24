package node

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
)

func TestRemoteSendAndSendFilesAutoResolveUniqueSharedRoom(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	alice, err := s.Register(ctx, "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	src := writeSource(t, "note.txt", "hello remote")
	farShort := b.id[:8]
	farTarget := "bob@" + farShort

	if _, err := s.Send(ctx, SendInput{Agent: alice.ID, Text: "no room yet", To: []string{farTarget}}); err == nil ||
		!strings.Contains(err.Error(), "names no machine") || !strings.Contains(err.Error(), "shared room") {
		t.Fatalf("0 matching rooms send: %v", err)
	}
	if _, err := s.Send(ctx, SendInput{Agent: alice.ID, Text: "no room file", To: []string{farTarget}, Files: []string{src}}); err == nil ||
		!strings.Contains(err.Error(), "names no machine") || !strings.Contains(err.Error(), "shared room") {
		t.Fatalf("0 matching rooms send files: %v", err)
	}

	room1 := a.create("team")
	if got := a.change(room1, Change{Kind: core.EntryAdd, Target: b.id, Name: "b", History: true}); got.Effect != EffectApplied {
		t.Fatalf("add b to team: %+v", got)
	}

	localSent, err := s.Send(ctx, SendInput{Agent: alice.ID, Text: "stay local", To: []string{"carol@" + a.id[:8]}})
	if err != nil || localSent.Room != s.LocalRoom() || localSent.Label != LocalLabel {
		t.Fatalf("local target did not stay local: %+v %v", localSent, err)
	}

	sent, err := s.Send(ctx, SendInput{Agent: alice.ID, Text: "one shared room", To: []string{farTarget}})
	if err != nil || sent.Room != room1 || sent.Label != "team" {
		t.Fatalf("1 matching room send: %+v %v", sent, err)
	}
	fileSent, err := s.Send(ctx, SendInput{Agent: alice.ID, Text: "one shared room file", To: []string{farTarget}, Files: []string{src}})
	if err != nil || fileSent.Room != room1 || fileSent.Label != "team" || fileSent.State != RequestSent {
		t.Fatalf("1 matching room send files: %+v %v", fileSent, err)
	}

	room2 := a.create("ops")
	if got := a.change(room2, Change{Kind: core.EntryAdd, Target: b.id, Name: "b", History: true}); got.Effect != EffectApplied {
		t.Fatalf("add b to ops: %+v", got)
	}

	for name, call := range map[string]func() error{
		"send": func() error {
			_, err := s.Send(ctx, SendInput{Agent: alice.ID, Text: "ambiguous", To: []string{farTarget}})
			return err
		},
		"send_files": func() error {
			_, err := s.Send(ctx, SendInput{Agent: alice.ID, Text: "ambiguous file", To: []string{farTarget}, Files: []string{src}})
			return err
		},
	} {
		err := call()
		if err == nil || !strings.Contains(err.Error(), "2 shared rooms") || !strings.Contains(err.Error(), "team ("+room1+")") ||
			!strings.Contains(err.Error(), "ops ("+room2+")") || !strings.Contains(err.Error(), "--room ROOM") {
			t.Fatalf("2 matching rooms %s: %v", name, err)
		}
	}

	explicit, err := s.Send(ctx, SendInput{Agent: alice.ID, Room: "ops", Text: "explicit room", To: []string{farTarget}})
	if err != nil || explicit.Room != room2 || explicit.Label != "ops" {
		t.Fatalf("explicit room send: %+v %v", explicit, err)
	}
}

func TestRemoteSendRefusesDisjointRoomsAmbiguousPrefixAcrossRoomsAndTooManyRecipients(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns := filesNet(t, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	alice, err := s.Register(ctx, "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	roomB := a.create("room-b")
	if got := a.change(roomB, Change{Kind: core.EntryAdd, Target: b.id, Name: "b", History: true}); got.Effect != EffectApplied {
		t.Fatalf("add b: %+v", got)
	}
	roomC := a.create("room-c")
	if got := a.change(roomC, Change{Kind: core.EntryAdd, Target: c.id, Name: "c", History: true}); got.Effect != EffectApplied {
		t.Fatalf("add c: %+v", got)
	}

	assertEmpty := func(rooms ...string) {
		t.Helper()
		for _, r := range rooms {
			es, err := s.History(ctx, "", r, "", 10)
			if err != nil || len(es) != 0 {
				t.Fatalf("room %s unexpectedly has %d messages (err %v)", r, len(es), err)
			}
		}
	}

	disjoint := []string{"bob@" + b.id[:8], "carol@" + c.id[:8]}
	if _, err := s.Send(ctx, SendInput{Agent: alice.ID, Text: "disjoint", To: disjoint}); err == nil ||
		!strings.Contains(err.Error(), "names no machine") || !strings.Contains(err.Error(), "shared room") {
		t.Fatalf("disjoint rooms send: %v", err)
	}
	src := writeSource(t, "disjoint.txt", "data")
	if _, err := s.Send(ctx, SendInput{Agent: alice.ID, Text: "disjoint file", To: disjoint, Files: []string{src}}); err == nil ||
		!strings.Contains(err.Error(), "names no machine") || !strings.Contains(err.Error(), "shared room") {
		t.Fatalf("disjoint rooms send files: %v", err)
	}
	assertEmpty(s.LocalRoom(), roomB, roomC)

	tooManyGiven := make([]string, maxGivenTo+1)
	for i := range tooManyGiven {
		tooManyGiven[i] = fmt.Sprintf("agent%d@%08x", i, 0x10000000+i)
	}
	if _, err := s.Send(ctx, SendInput{Agent: alice.ID, Text: "too many names", To: tooManyGiven}); err == nil ||
		!strings.Contains(err.Error(), "at most") {
		t.Fatalf("too many given names: %v", err)
	}
	tooManyRemote := make([]string, core.MaxTo+1)
	for i := range tooManyRemote {
		tooManyRemote[i] = fmt.Sprintf("agent%d@%s", i, b.id[:8])
	}
	if _, err := s.Send(ctx, SendInput{Agent: alice.ID, Text: "too many remote", To: tooManyRemote}); err == nil ||
		!strings.Contains(err.Error(), "at most") {
		t.Fatalf("too many remote targets: %v", err)
	}
	assertEmpty(s.LocalRoom(), roomB, roomC)

	aliases := make([]string, core.MaxTo+5)
	for i := range aliases {
		aliases[i] = "bob@" + b.id[:MinMachinePrefix+i]
	}
	aliasSent, err := s.Send(ctx, SendInput{Agent: alice.ID, Text: "prefix aliases collapse", To: aliases})
	if err != nil || aliasSent.Room != roomB || len(aliasSent.To) != 1 || aliasSent.To[0].Node != b.id {
		t.Fatalf("prefix aliases to same remote machine: %+v %v", aliasSent, err)
	}

	clock := lclock()
	host := newLNode(t, "host", clock)
	t1 := newLNodeAs(t, "t1", twinA, clock)
	t2 := newLNodeAs(t, "t2", twinB, clock)
	if t1.id == t2.id || short(t1.id) != short(t2.id) {
		t.Fatalf("keys %s and %s do not share short id", t1.id, t2.id)
	}
	r1 := host.create("twin-one")
	if got := host.change(r1, Change{Kind: core.EntryAdd, Target: t1.id, Name: "t1", History: true}); got.Effect != EffectApplied {
		t.Fatalf("add t1: %+v", got)
	}
	r2 := host.create("twin-two")
	if got := host.change(r2, Change{Kind: core.EntryAdd, Target: t2.id, Name: "t2", History: true}); got.Effect != EffectApplied {
		t.Fatalf("add t2: %+v", got)
	}
	hs, err := OpenSurface(ctx, host.m, host.r, SurfaceOpts{Name: "host"})
	if err != nil {
		t.Fatal(err)
	}
	sender, err := hs.Register(ctx, "test", "sender", "/w/sender")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hs.Send(ctx, SendInput{Agent: sender.ID, Text: "ambiguous prefix", To: []string{"bob@" + t1.id[:8]}}); err == nil ||
		!strings.Contains(err.Error(), "share that short id") {
		t.Fatalf("ambiguous prefix across rooms: %v", err)
	}
	for _, r := range []string{hs.LocalRoom(), r1, r2} {
		es, err := hs.History(ctx, "", r, "", 10)
		if err != nil || len(es) != 0 {
			t.Fatalf("room %s should have 0 messages after ambiguous prefix refusal, got %d (err %v)", r, len(es), err)
		}
	}
	if sent, err := hs.Send(ctx, SendInput{Agent: sender.ID, Room: "twin-one", Text: "scoped ok", To: []string{"bob@" + t1.id[:8]}}); err != nil || sent.Room != r1 {
		t.Fatalf("room-scoped send with twin prefix: %+v %v", sent, err)
	}
}

func TestRemoteSendClientRefRetryAndMembershipSwapSafety(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	alice, err := s.Register(ctx, "test", "alice", "/w/alice")
	if err != nil {
		t.Fatal(err)
	}
	room1 := a.create("team")
	if got := a.change(room1, Change{Kind: core.EntryAdd, Target: b.id, Name: "b", History: true}); got.Effect != EffectApplied {
		t.Fatalf("add b to team: %+v", got)
	}
	in := SendInput{Agent: alice.ID, Text: "deliver once", To: []string{"bob@" + b.id[:8]}, ClientRef: "retry-key-1"}
	first, err := s.Send(ctx, in)
	if err != nil || first.Room != room1 || first.Already {
		t.Fatalf("first send: %+v %v", first, err)
	}

	room2 := a.create("ops")
	if got := a.change(room2, Change{Kind: core.EntryAdd, Target: b.id, Name: "b", History: true}); got.Effect != EffectApplied {
		t.Fatalf("add b to ops: %+v", got)
	}

	retry, err := s.Send(ctx, in)
	if err != nil || !retry.Already || retry.ID != first.ID || retry.Room != room1 {
		t.Fatalf("keyed retry after second room joined: %+v %v", retry, err)
	}
	if es, err := s.History(ctx, "", room1, "", 10); err != nil || len(es) != 1 {
		t.Fatalf("team history after retry: %d %v", len(es), err)
	}
	if es, err := s.History(ctx, "", room2, "", 10); err != nil || len(es) != 0 {
		t.Fatalf("ops history after retry: %d %v", len(es), err)
	}

	clock := lclock()
	host := newLNode(t, "host", clock)
	t1 := newLNodeAs(t, "t1", twinA, clock)
	t2 := newLNodeAs(t, "t2", twinB, clock)
	if t1.id == t2.id || short(t1.id) != short(t2.id) {
		t.Fatalf("keys %s and %s do not share short id", t1.id, t2.id)
	}
	if err := NewFiles(host.r, nil, FilesOpts{}).Start(ctx); err != nil {
		t.Fatal(err)
	}
	swapRoom := host.create("swap")
	if got := host.change(swapRoom, Change{Kind: core.EntryAdd, Target: t1.id, Name: "t1", History: true}); got.Effect != EffectApplied {
		t.Fatalf("add t1: %+v", got)
	}
	hs, err := OpenSurface(ctx, host.m, host.r, SurfaceOpts{Name: "host"})
	if err != nil {
		t.Fatal(err)
	}
	sender, err := hs.Register(ctx, "test", "sender", "/w/sender")
	if err != nil {
		t.Fatal(err)
	}

	swapped := false
	hs.beforeAddressees = func() {
		if swapped {
			return
		}
		swapped = true
		if got := host.change(swapRoom, Change{Kind: core.EntryRemove, Target: t1.id}); got.Effect != EffectApplied {
			t.Errorf("remove t1: %+v", got)
		}
		if got := host.change(swapRoom, Change{Kind: core.EntryAdd, Target: t2.id, Name: "t2", History: true}); got.Effect != EffectApplied {
			t.Errorf("add t2: %+v", got)
		}
	}
	if _, err := hs.Send(ctx, SendInput{Agent: sender.ID, Text: "must not retarget", To: []string{"bob@" + t1.id[:8]}}); err == nil ||
		!strings.Contains(err.Error(), "names no machine") {
		t.Fatalf("send after membership swap should refuse retargeting: %v", err)
	}

	if got := host.change(swapRoom, Change{Kind: core.EntryRemove, Target: t2.id}); got.Effect != EffectApplied {
		t.Fatalf("remove t2: %+v", got)
	}
	if got := host.change(swapRoom, Change{Kind: core.EntryAdd, Target: t1.id, Name: "t1", History: true}); got.Effect != EffectApplied {
		t.Fatalf("re-add t1: %+v", got)
	}
	swapped = false
	src := writeSource(t, "swap.txt", "secret payload")
	if _, err := hs.Send(ctx, SendInput{Agent: sender.ID, Text: "file must not retarget", To: []string{"bob@" + t1.id[:8]}, Files: []string{src}}); err == nil ||
		!strings.Contains(err.Error(), "names no machine") {
		t.Fatalf("send files after membership swap should refuse retargeting: %v", err)
	}
	if es, err := hs.History(ctx, "", swapRoom, "", 10); err != nil || len(es) != 0 {
		t.Fatalf("swap room should have 0 messages, got %d (err %v)", len(es), err)
	}
}
