package node

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/wire"
)

// heldLink answers for the slow computers only once open is closed. Each value
// sent to fail ends one of their calls.
type heldLink struct {
	wire.FileTransport
	slow    map[string]bool
	entered chan string
	open    chan struct{}
	fail    chan struct{}
}

func (l *heldLink) GetFile(ctx context.Context, peer string, q wire.FileGet) (*wire.FileReply, error) {
	if l.slow[peer] {
		l.entered <- peer
		select {
		case <-l.open:
		case <-l.fail:
			return nil, errors.New("no answer")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return l.FileTransport.GetFile(ctx, peer, q)
}

func (n *fnode) hold(slow ...*fnode) *heldLink {
	l := &heldLink{FileTransport: n.f.t, slow: map[string]bool{}, entered: make(chan string, 16), open: make(chan struct{}),
		fail: make(chan struct{})}
	for _, s := range slow {
		l.slow[s.id] = true
	}
	n.f.t = l
	return l
}

// tickAlone fails if a round of the file work waits for a download.
func (n *fnode) tickAlone() {
	n.t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); n.f.Tick(context.Background()) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		n.t.Fatal("the round waits for the slow download")
	}
}

// fileKept is a file in a room where n keeps all files.
type fileKept struct{ room, msg, sha string }

func (k fileKept) here(t *testing.T, n *fnode) bool { return heldFor(t, n, k.room, k.sha, k.msg) != "" }

// keptFrom sends a file in a new room of from. n has its list then, and not the file.
func keptFrom(t *testing.T, n, from *fnode, name string) fileKept {
	t.Helper()
	room := fileRoom(t, from, n)
	if err := n.st.SetFileMode(context.Background(), room, "keep"); err != nil {
		t.Fatal(err)
	}
	msg, res := from.sendFiles(room, "alice", name, writeSource(t, name, name+" 0123456789"))
	n.pullAll(room, from)
	n.f.tickRoom(context.Background(), room)
	n.f.Wait()
	if !listHere(t, n, room, msg) {
		t.Fatal("no list")
	}
	return fileKept{room, msg, res.Files[0].SHA384}
}

func TestASlowDownloadHoldsUpNoOtherRoom(t *testing.T) {
	ns := filesNet(t, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	keptFrom(t, c, a, "large.bin")
	other := fileRoom(t, b, c)
	l := c.hold(a)
	c.tickAlone() // it wants the file
	c.tickAlone()
	if got := <-l.entered; got != a.id {
		t.Fatalf("asked %s", got)
	}

	b.sendFiles(other, "alice", "small", writeSource(t, "s.bin", "x"))
	c.mustPull(other, b.pnode, PullOpts{Offer: true})
	c.tickAlone()
	if !listHere(t, c, other, b.records(other)[0].ID()) {
		t.Fatal("the list of the other room waits for the slow download")
	}
	close(l.open)
	c.f.Wait()
}

func TestDownloadsBesideAreFewAndTheRestFollows(t *testing.T) {
	ns := filesNet(t, "a", "b", "c", "d")
	d := ns[3]
	var kept []fileKept
	for i, from := range []*fnode{ns[0], ns[0], ns[1], ns[2]} {
		kept = append(kept, keptFrom(t, d, from, string(rune('k'+i))+".bin"))
	}
	l := d.hold(ns[:3]...)
	d.tickAlone()
	d.tickAlone()
	first, second := <-l.entered, <-l.entered
	if first == second {
		t.Fatal("two downloads from one computer")
	}
	d.tickAlone()
	select {
	case p := <-l.entered:
		t.Fatalf("a third download, from %s", p)
	default:
	}

	close(l.open)
	d.f.Wait()
	for len(d.f.soon) > 0 { // as Run does
		d.f.tickRoom(context.Background(), <-d.f.soon)
		d.f.Wait()
	}
	for i, k := range kept {
		if !k.here(t, d) {
			t.Errorf("file %d is not here", i)
		}
	}
}

func TestCloseEndsADownloadBeside(t *testing.T) {
	ns := filesNet(t, "a", "b")
	keptFrom(t, ns[1], ns[0], "f.bin")
	l := ns[1].hold(ns[0])
	ns[1].tickAlone()
	ns[1].tickAlone()
	<-l.entered
	ns[1].f.Close()
	if len(ns[1].f.beside.authors) != 0 {
		t.Fatal("Close did not wait for the download")
	}
}

// Two computers that answer nothing have more files each than a place may be
// kept for: a third computer gets a place after the first of them.
func TestAComputerThatAnswersNothingKeepsNoPlaceForItsNextFile(t *testing.T) {
	ns := filesNet(t, "a", "b", "c", "d")
	d := ns[3]
	for i, from := range []*fnode{ns[0], ns[1]} {
		k := keptFrom(t, d, from, string(rune('k'+i))+".bin")
		for j := range 3 {
			name := string(rune('p'+j)) + ".bin"
			from.sendFiles(k.room, "alice", name, writeSource(t, name, k.room+name))
		}
		d.pullAll(k.room, from)
		for range 2 { // the first file is here then, and three are wanted
			d.f.tickRoom(context.Background(), k.room)
			d.f.Wait()
		}
	}
	l := d.hold(ns[0], ns[1])
	d.tickAlone()
	d.tickAlone()
	<-l.entered
	<-l.entered
	third := keptFromWhile(t, d, ns[2], "healthy.bin")
	l.fail <- struct{}{}
	for deadline := time.Now().Add(10 * time.Second); !third.here(t, d); {
		select {
		case r := <-d.f.soon:
			d.f.tickRoom(context.Background(), r)
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("the third computer's file waits for all files of the others")
		}
	}
	d.f.Close()
}

// keptFromWhile is keptFrom while other downloads are under way.
func keptFromWhile(t *testing.T, n, from *fnode, name string) fileKept {
	t.Helper()
	room := fileRoom(t, from, n)
	if err := n.st.SetFileMode(context.Background(), room, "keep"); err != nil {
		t.Fatal(err)
	}
	msg, res := from.sendFiles(room, "alice", name, writeSource(t, name, name+" 0123456789"))
	n.mustPull(room, from.pnode, PullOpts{Offer: true})
	for range 3 { // the list, the want, and the search for a place
		n.f.tickRoom(context.Background(), room)
	}
	return fileKept{room, msg, res.Files[0].SHA384}
}
