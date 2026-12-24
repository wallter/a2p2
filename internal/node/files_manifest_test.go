package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestAManifestThatDoesNotArriveIsUnavailableAfterBoundedTries(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, _ := a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "never listed"))
	b.pullAll(room, a)
	a.net.down[a.id] = true
	for i := 0; i < core.ListTries+2; i++ {
		*b.clock = b.clock.Add(core.ListRetryMax)
		b.tickFiles()
	}
	var l store.FileList
	_ = b.st.View(context.Background(), func(rd *store.Reader) (err error) {
		l, _, err = rd.FileList(room, msg)
		return err
	})
	if l.State != store.ListUnavailable || l.Fails < core.ListTries {
		t.Fatalf("list %+v", l)
	}
	e := entryOf(t, b.inbox(room, "agent-b"), msg)
	if e.FilesNote != "file list unavailable" {
		t.Fatalf("entry %+v", e)
	}
}

func TestAnUnavailableFileListArrivesOnceItsAuthorIsBack(t *testing.T) {
	t.Parallel()
	for _, outbound := range []bool{false, true} {
		ns := filesNet(t, "a", "b")
		a, b := ns[0], ns[1]
		room := fileRoom(t, a, b)
		msg, res := a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "never listed"))
		b.pullAll(room, a)
		if outbound {
			a.net.noInbound[a.id] = true
		}
		a.net.down[a.id] = true
		for i := 0; i < core.ListTries+50; i++ {
			*b.clock = b.clock.Add(core.ListRetryMax)
			b.tickFiles()
		}
		if e := entryOf(t, b.inbox(room, "agent-b"), msg); e.FilesNote != "file list unavailable" {
			t.Fatalf("outbound %v: entry %+v", outbound, e)
		}
		a.net.down[a.id] = false
		for i := 0; i < 2; i++ {
			*b.clock = b.clock.Add(core.ListRetryMax)
			b.tickFiles()
			a.pullAll(room, b)
			a.tickFiles()
		}
		if !listHere(t, b, room, msg) {
			t.Fatalf("outbound %v: the list did not arrive", outbound)
		}
		if e := entryOf(t, b.inbox(room, "agent-b"), msg); e.FilesNote != "" || len(e.Files) != 1 || e.Files[0].SHA384 != res.Files[0].SHA384 {
			t.Fatalf("outbound %v: entry %+v", outbound, e)
		}
	}
}

func TestAManifestThatMatchesItsHashButIsInvalidIsInvalidForGoodAndNothingIsFetched(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)

	bad := []byte(`{"v":1,"salt":"` + strings.Repeat("0a", 16) + `","files":[{"name":"a/b","size":1,"sha384":"` + strings.Repeat("a", 96) + `"}]}`)
	msha := core.SHA384Hex(bad)
	msg := a.sendWithManifest(room, "alice", "bad list", msha, bad)
	b.pullAll(room, a)
	b.tickFiles()
	var l store.FileList
	_ = b.st.View(context.Background(), func(rd *store.Reader) (err error) {
		l, _, err = rd.FileList(room, msg)
		return err
	})
	if l.State != store.ListInvalid {
		t.Fatalf("list %+v", l)
	}
	e := entryOf(t, b.inbox(room, "agent-b"), msg)
	if e.FilesNote != "invalid file list" || len(e.Files) != 0 {
		t.Fatalf("entry %+v", e)
	}
}

func (n *fnode) sendWithManifest(room, agent, text, msha string, man []byte) string {
	n.t.Helper()
	n.tick()
	s, err := n.m.write(context.Background(), room, agent, func(v *roomView, f *core.RecordFields) error {
		f.Kind, f.Text, f.Files = core.KindMessage, text, msha
		return nil
	})
	if err != nil {
		n.t.Fatal(err)
	}
	p, err := n.st.ReservePart(context.Background(), room, s.ID, msha, int64(len(man)), *n.clock)
	if err != nil {
		n.t.Fatal(err)
	}
	w, err := n.st.OpenPart(p, 0)
	if err != nil {
		n.t.Fatal(err)
	}
	w.Write(man)
	w.Close()
	if err := n.st.PartHave(context.Background(), p, int64(len(man))); err != nil {
		n.t.Fatal(err)
	}
	p.Have = int64(len(man))
	if err := n.st.CommitPart(context.Background(), p, store.HowSent, nil, *n.clock, nil); err != nil {
		n.t.Fatal(err)
	}
	return s.ID
}

func TestAFileExpiresWithItsTextByEachHoldersClock(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "short lived"))
	sha := res.Files[0].SHA384
	b.pullAll(room, a)
	b.tickFiles()
	b.inbox(room, "agent-b")
	if r, err := b.fetch(room, "agent-b", sha); err != nil || r.State != FetchHere {
		t.Fatalf("%+v %v", r, err)
	}
	*b.clock = b.clock.Add(store.Retention + time.Minute)
	b.tickFiles()
	if heldFor(t, b, room, sha, msg) != "" {
		t.Fatal("bytes outlived their text")
	}
}

func TestARemovedMachineIsNotServedAFile(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "members only"))
	b.pullAll(room, a)
	a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
	_, err := a.f.ServeGet(context.Background(), b.id, wire.FileGet{Room: room, Msg: msg, SHA384: res.Files[0].SHA384})
	var pe *wire.PullError
	if !errors.As(err, &pe) || pe.Code != wire.CodeNotMember {
		t.Fatalf("a removed machine: %v", err)
	}
}

func TestANewcomerWithoutHistoryGetsNeitherTheListNorTheBytesOfAnEarlierFile(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "before c", writeSource(t, "x.txt", "history"))
	b.pullAll(room, a)
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "c"})
	c.pin(room, a.lnode)
	for _, sha := range []string{res.Files[0].SHA384, a.manifestOf(room, msg)} {
		if _, err := a.f.ServeGet(context.Background(), c.id, wire.FileGet{Room: room, Msg: msg, SHA384: sha}); err != wire.ErrNotHeldFile {
			t.Fatalf("a newcomer without history was served %s: %v", sha, err)
		}
	}
}

func (n *fnode) manifestOf(room, msg string) string {
	var m string
	_ = n.st.View(context.Background(), func(rd *store.Reader) (err error) {
		m, _, err = rd.FileSet(room, msg)
		return err
	})
	return m
}

func TestAReplacementListsOnlyTheFilesItsWriterListsAgain(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "two files", writeSource(t, "keep.txt", "kept"), writeSource(t, "drop.txt", "dropped"))
	keep, drop := res.Files[0].SHA384, res.Files[1].SHA384
	a.tick()
	r2, err := a.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "one file"}, Replaces: msg,
		Files: []string{KeptPrefix + keep}})
	if err != nil {
		t.Fatal(err)
	}
	if c, err := a.f.ApproveSend(context.Background(), r2.Request, r2.Terms); err != nil || c.State != store.RequestApproved {
		t.Fatalf("%+v %v", c, err)
	}
	if heldFor(t, a, room, keep, msg) == "" || heldFor(t, a, room, drop, msg) != "" {
		t.Fatal("the replacement did not keep exactly the file listed again")
	}
}

func TestKeepingAFileFailsIfTheReplacedVersionChangesBeforeApproval(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "one", writeSource(t, "k.txt", "kept?"))
	r2, err := a.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: room, Agent: "alice", Text: "two"}, Replaces: msg,
		Files: []string{KeptPrefix + res.Files[0].SHA384}})
	if err != nil {
		t.Fatal(err)
	}
	a.tick()
	if _, err := a.m.Replace(context.Background(), room, "alice", msg, "meanwhile"); err != nil {
		t.Fatal(err)
	}
	c, err := a.f.ApproveSend(context.Background(), r2.Request, r2.Terms)
	if err != nil || c.State != store.RequestFailed {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestAnAgentShownAMessageBeforeItsFileListArrivedMayFetchOnceItIsHeld(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "with a file", writeSource(t, "x.txt", "read early"))
	b.pullAll(room, a)
	e := entryOf(t, b.inbox(room, "agent-b"), msg)
	if !e.FilesPending {
		t.Fatalf("the list was already here: %+v", e)
	}
	b.tickFiles()
	r, err := b.fetch(room, "agent-b", res.Files[0].SHA384)
	if err != nil || (r.State != FetchHere && r.State != FetchComing && r.State != FetchFetching) {
		t.Fatalf("fetch after the list arrived: %+v %v", r, err)
	}
}
