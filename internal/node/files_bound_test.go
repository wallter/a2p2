package node

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func TestACopiedCommitmentGetsNoListNoWantAndNoBytes(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	ctx := context.Background()
	room := fileRoom(t, a, b)
	if err := b.st.SetFileMode(ctx, room, store.FilesKeep); err != nil {
		t.Fatal(err)
	}
	m1, res := a.sendFiles(room, "alice", "before c", writeSource(t, "secret.txt", "hidden from c"))
	hidden := res.Files[0].SHA384
	b.pullAll(room, a)
	b.tickFiles()
	if !listHere(t, b, room, m1) {
		t.Fatal("b has no list for m1")
	}
	h := b.manifestOf(room, m1)

	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "c"})
	a.net.noInbound[c.id] = true
	c.pin(room, a.lnode)
	c.pull(room, a.lnode)
	c.register("agent-c")
	b.pullAll(room, a)
	c.tick()
	s, err := c.m.write(ctx, room, "agent-c", func(v *roomView, f *core.RecordFields) error {
		f.Kind, f.Text, f.Files = core.KindMessage, "mine", h
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	m2 := s.ID
	var wants [][2]string
	a.net.tamper = func(from, to string, resp *wire.PullResponse) {
		for _, w := range resp.Want {
			wants = append(wants, [2]string{to, w.H})
		}
	}
	c.pullAll(room, b)
	c.pullAll(room, b)
	for i := 0; i < 3; i++ {
		b.tickFiles()
		a.tickFiles()
		c.pullAll(room, b)
		c.pullAll(room, a)
	}

	for _, w := range wants {
		if w[1] == hidden {
			t.Fatalf("a want naming a hidden file went to %s", w[0][:8])
		}
	}
	if listHere(t, b, room, m2) {
		t.Fatal("b took m1's list as m2's")
	}
	for _, srv := range []*fnode{a, b} {
		for _, msg := range []string{m1, m2} {
			for _, sha := range []string{hidden, h} {
				fs, err := srv.f.ServeGet(ctx, c.id, wire.FileGet{Room: room, Msg: msg, SHA384: sha})
				if err == nil {
					if fs.Body != nil {
						fs.Body.Close()
					}
					if fs.Status != 202 || sha == hidden {
						t.Fatalf("%s answered c %d for %s of %s", srv.name, fs.Status, sha[:8], msg[:8])
					}
				}
			}
		}
	}
	for _, sv := range b.fn.served {
		if sv[1] == c.id {
			t.Fatalf("c was served %s by %s", sv[2][:8], sv[0][:8])
		}
	}

	_ = b.st.View(ctx, func(rd *store.Reader) error {
		ws, err := rd.FileWants(room)
		for _, w := range ws {
			if w.Author == c.id && w.SHA384 != h {
				t.Errorf("b wants %s of c", w.SHA384[:8])
			}
		}
		return err
	})
	if slices.ContainsFunc(wants, func(w [2]string) bool { return w[0] == c.id && w[1] != h }) {
		t.Fatal("a want for something other than m2's manifest went to c")
	}
}

func (n *fnode) manifestBytes(room, msg string) []byte {
	n.t.Helper()
	b, err := n.st.OpenBlob(room, n.manifestOf(room, msg))
	if err != nil {
		n.t.Fatal(err)
	}
	defer b.Close()
	out, _ := io.ReadAll(b)
	return out
}

func TestARefusalOfAMessageThePeerMayNotReadLooksUpNoAttachment(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "before c", writeSource(t, "x.txt", "history"))
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "c"})
	for _, m := range []string{msg, strings.Repeat("1", 32)} {
		ck, err := a.f.check(context.Background(), room, m, res.Files[0].SHA384, c.id)
		if err != nil {
			t.Fatal(err)
		}
		if ck.mf != nil {
			t.Fatalf("attachment rows were read for %s before the permission", m)
		}
	}
}
