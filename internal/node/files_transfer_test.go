package node

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func (f *Files) carryOffFor(ctx context.Context, room string, srv *Files) error {
	return srv.m.st.SetFileMode(ctx, room, store.FilesOff)
}

func TestARevocationStopsATransferInProgress(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "a longer file, several chunks"))
	b.pullAll(room, a)
	ctx := context.Background()
	fs, err := a.f.ServeGet(ctx, b.id, wire.FileGet{Room: room, Msg: msg, SHA384: res.Files[0].SHA384})
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Body.Close()
	buf := make([]byte, 2)
	if _, err := fs.Body.Read(buf); err != nil {
		t.Fatal(err)
	}
	a.tick()
	if _, err := a.m.Withdraw(ctx, room, "alice", msg); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(fs.Body); !errors.Is(err, errRevoked) {
		t.Fatalf("the response went on after the withdraw: %v", err)
	}
}

func TestFileTransfersAreLimitedPerPeerAndInAll(t *testing.T) {
	t.Parallel()
	tr := newTransfers(core.FileTransfers)
	r1, err := tr.take("p0", dirOut)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tr.take("p0", dirOut); !errors.Is(err, errPeerBusy) {
		t.Fatalf("second to one peer: %v", err)
	}
	if r, err := tr.take("p0", dirIn); err != nil {
		t.Fatalf("the other direction: %v", err)
	} else {
		r()
	}
	for i := 1; i < core.FileTransfers; i++ {
		if _, err := tr.take("p"+string(rune('0'+i)), dirOut); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tr.take("p9", dirOut); !errors.Is(err, errAllBusy) {
		t.Fatalf("over the machine's limit: %v", err)
	}
	r1()
	r1()
	if _, err := tr.take("p9", dirOut); err != nil {
		t.Fatalf("after one ended: %v", err)
	}
	if b := busy(errPeerBusy).(*wire.PullError); b.Status != 429 || b.Code != wire.CodeRateLimited {
		t.Fatalf("%+v", b)
	}
	if b := busy(errAllBusy).(*wire.PullError); b.Status != 503 {
		t.Fatalf("%+v", b)
	}
}

type blockingReader struct {
	data []byte
	done chan struct{}
}

func (b *blockingReader) Read(p []byte) (int, error) {
	if len(b.data) > 0 {
		n := copy(p, b.data)
		b.data = b.data[n:]
		return n, nil
	}
	<-b.done
	return 0, io.ErrClosedPipe
}

func (b *blockingReader) Close() error {
	select {
	case <-b.done:
	default:
		close(b.done)
	}
	return nil
}

func TestASlowTransferIsCut(t *testing.T) {
	t.Parallel()

	br := &blockingReader{data: []byte("ab"), done: make(chan struct{})}
	rr := wire.LimitRate(br, wire.RateLimits{Total: time.Hour, Window: 20 * time.Millisecond, MinRate: 1 << 20})
	stop := rr.Watch(func() { br.Close() })
	defer stop()
	done := make(chan error, 1)
	go func() { _, err := io.ReadAll(rr); done <- err }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a stalled transfer was not cut")
	}
	if !rr.Slow() {
		t.Fatal("not counted as slow")
	}

	clock := time.Unix(0, 0)
	rr = wire.LimitRate(strings.NewReader("abc"), wire.RateLimits{Total: time.Second, Window: time.Hour, MinRate: 1,
		Now: func() time.Time { return clock }})
	clock = clock.Add(2 * time.Second)
	if _, err := rr.Read(make([]byte, 3)); !errors.Is(err, wire.ErrSlow) {
		t.Fatalf("past the total time: %v", err)
	}
}

func TestAnOffsetPastTheSizeIsRefusedBeforeArithmetic(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "ten bytes!"))
	b.pullAll(room, a)
	for _, off := range []int64{10, 1 << 62, -1} {
		_, err := a.f.ServeGet(context.Background(), b.id, wire.FileGet{Room: room, Msg: msg, SHA384: res.Files[0].SHA384, Offset: off})
		var pe *wire.PullError
		if !errors.As(err, &pe) || pe.Status != 416 {
			t.Errorf("offset %d: %v", off, err)
		}
	}
}

func TestPullsAreAnsweredWhileFilesTransfer(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "held open"))
	b.pullAll(room, a)

	var bodies []io.Closer
	fs, err := a.f.ServeGet(context.Background(), b.id, wire.FileGet{Room: room, Msg: msg, SHA384: res.Files[0].SHA384})
	if err != nil {
		t.Fatal(err)
	}
	bodies = append(bodies, fs.Body)
	defer func() {
		for _, b := range bodies {
			b.Close()
		}
	}()
	a.send(room, "alice", "while a file is open")
	done := make(chan struct{})
	go func() { b.mustPull(room, a.pnode, PullOpts{}); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a pull waited for a file transfer")
	}
}

func TestAResponseInProgressStopsWhenItsTextExpiresByTheClock(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	msg, res := a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "a file that expires mid-way"))
	b.pullAll(room, a)
	fs, err := a.f.ServeGet(context.Background(), b.id, wire.FileGet{Room: room, Msg: msg, SHA384: res.Files[0].SHA384})
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Body.Close()
	if _, err := fs.Body.Read(make([]byte, 2)); err != nil {
		t.Fatal(err)
	}
	*a.clock = a.clock.Add(store.Retention + time.Minute)
	if _, err := io.ReadAll(fs.Body); !errors.Is(err, errRevoked) {
		t.Fatalf("the response went on after its text expired: %v", err)
	}
}

func TestAnUploadInProgressStopsWhenTheWantEnds(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	a.net.noInbound[a.id] = true
	room := fileRoom(t, a, b)
	msg, _ := a.sendFiles(room, "alice", "x", writeSource(t, "x.txt", "upload me"))
	a.pullAll(room, b)
	b.tickFiles()
	var w store.FileWant
	_ = b.st.View(context.Background(), func(rd *store.Reader) (err error) {
		ws, err := rd.FileWants(room)
		if len(ws) == 1 {
			w = ws[0]
		}
		return err
	})
	man := a.manifestBytes(room, msg)

	body := &hookReader{data: man, before: func() { _ = b.st.DropWant(context.Background(), room, msg, w.SHA384) }}
	if _, err := b.f.ServePut(context.Background(), a.id, wire.FilePut{Room: room, Msg: msg, SHA384: w.SHA384,
		Length: int64(len(man)), Total: int64(len(man))}, body); err != wire.ErrNotHeldFile {
		t.Fatalf("an upload whose want ended: %v", err)
	}
	if listHere(t, b, room, msg) {
		t.Fatal("bytes nobody wants any more were stored")
	}
}

type hookReader struct {
	data   []byte
	before func()
}

func (h *hookReader) Read(p []byte) (int, error) {
	if h.before != nil {
		h.before()
		h.before = nil
	}
	if len(h.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, h.data)
	h.data = h.data[n:]
	return n, nil
}

func TestFileTransfersShareOneCapAcrossBothDirections(t *testing.T) {
	t.Parallel()
	tr := newTransfers(core.FileTransfers)
	for i := 0; i < core.FileTransfers; i++ {
		dir := dirIn
		if i%2 == 0 {
			dir = dirOut
		}
		if _, err := tr.take("p"+string(rune('a'+i)), dir); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{dirIn, dirOut} {
		if _, err := tr.take("pz", dir); !errors.Is(err, errAllBusy) {
			t.Fatalf("a ninth transfer %s: %v", dir, err)
		}
	}
}
