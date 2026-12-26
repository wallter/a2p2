package node

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type memFiles struct {
	net   *memNet
	mu    sync.Mutex
	nodes map[string]*Files

	served [][3]string

	puts [][3]string

	asked [][3]string
}

func newMemFiles(net *memNet) *memFiles { return &memFiles{net: net, nodes: map[string]*Files{}} }

type memFileLink struct {
	n    *memFiles
	from string
}

func (l memFileLink) CanDial(peer string) bool {
	l.n.net.mu.Lock()
	defer l.n.net.mu.Unlock()
	return !l.n.net.noInbound[peer] && !l.n.net.down[peer]
}

func (l memFileLink) server(peer string) *Files {
	l.n.mu.Lock()
	defer l.n.mu.Unlock()
	return l.n.nodes[peer]
}

func (l memFileLink) GetFile(ctx context.Context, peer string, q wire.FileGet) (*wire.FileReply, error) {
	l.n.mu.Lock()
	l.n.asked = append(l.n.asked, [3]string{l.from, peer, q.SHA384})
	l.n.mu.Unlock()
	s := l.server(peer)
	if s == nil || !l.CanDial(peer) {
		return nil, errUnreachable
	}
	fs, err := s.ServeGet(ctx, l.from, q)
	var pe *wire.PullError
	if errors.As(err, &pe) {
		return &wire.FileReply{Status: pe.Status, RetryAfter: pe.RetryAfter}, nil
	}
	if err != nil {
		return nil, err
	}
	if fs.Body == nil {
		return &wire.FileReply{Status: fs.Status, State: fs.State, RetryAfter: fs.RetryAfter}, nil
	}

	b, err := io.ReadAll(fs.Body)
	fs.Body.Close()
	if err != nil {
		return nil, err
	}
	l.n.mu.Lock()
	l.n.served = append(l.n.served, [3]string{peer, l.from, q.SHA384})
	l.n.mu.Unlock()
	return &wire.FileReply{Status: fs.Status, Total: fs.Total, Offset: fs.Offset, Length: int64(len(b)),
		Body: io.NopCloser(bytes.NewReader(b))}, nil
}

func (l memFileLink) PutFile(ctx context.Context, peer string, q wire.FilePut, body io.Reader) (int, int64, error) {
	s := l.server(peer)
	if s == nil {
		return 0, 0, errUnreachable
	}

	have, err := s.ServePut(ctx, l.from, q, body)
	var pe *wire.PullError
	if errors.As(err, &pe) {
		return pe.Status, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	l.n.mu.Lock()
	l.n.puts = append(l.n.puts, [3]string{l.from, peer, q.SHA384})
	l.n.mu.Unlock()
	return 200, have, nil
}

type fnode struct {
	*pnode
	f  *Files
	fn *memFiles
}

func newFNode(t *testing.T, net *memNet, fn *memFiles, name string, clock *time.Time) *fnode {
	t.Helper()
	p := newPNode(t, net, name, newLNode(t, name, clock))
	n := &fnode{pnode: p, fn: fn}
	n.attachFiles()
	return n
}

func (n *fnode) attachFiles() {
	n.f = NewFiles(n.r, memFileLink{n.fn, n.id}, FilesOpts{Chunk: 4})

	n.t.Cleanup(n.f.Close)
	n.x.UseFiles(n.f)
	n.fn.mu.Lock()
	n.fn.nodes[n.id] = n.f
	n.fn.mu.Unlock()
	if err := n.f.Start(context.Background()); err != nil {
		n.t.Fatal(err)
	}
}

func (n *fnode) sendFiles(room, agent, text string, paths ...string) (string, FileSendResult) {
	n.t.Helper()
	n.tick()
	res, err := n.f.RequestSend(context.Background(), FileSend{Draft: Draft{Room: room, Agent: agent, Text: text}, Files: paths})
	if err != nil {
		n.t.Fatal(err)
	}
	if res.State == RequestSent {
		return res.Message, res
	}
	c, err := n.f.ApproveSend(context.Background(), res.Request, res.Terms)
	if err != nil || c.State != store.RequestApproved {
		n.t.Fatalf("approve: %+v %v", c, err)
	}
	return c.Entry, res
}

func (n *fnode) fetch(room, agent, sha string) (FetchResult, error) {

	r, err := n.f.Fetch(context.Background(), FetchOpts{Agent: agent, Room: room, SHA384: sha,
		Wait: time.Duration(core.MaxFetchWaitMS) * time.Millisecond})
	n.f.Wait()
	return r, err
}

func (n *fnode) tickFiles() {
	n.f.Tick(context.Background())
	n.f.Wait()
}

func (n *fnode) pullAll(room string, s *fnode) {
	n.t.Helper()
	n.mustPull(room, s.pnode, PullOpts{Offer: true})
	n.f.Wait()
	s.f.Wait()
}

func writeSource(t *testing.T, name, data string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func fileRoom(t *testing.T, a, b *fnode, more ...*fnode) string {
	t.Helper()
	room := a.create("team")
	all := append([]*fnode{b}, more...)
	for _, o := range all {
		a.change(room, Change{Kind: core.EntryAdd, Target: o.id, Name: o.name, History: true})
	}
	for _, o := range all {
		o.pin(room, a.lnode)
		o.pull(room, a.lnode)
		o.register("agent-" + o.name)
	}
	a.register("alice")

	for _, n := range append([]*fnode{a}, all...) {
		n.askFirst(room, true)
	}
	return room
}

func (n *fnode) askFirst(room string, ask bool) {
	n.t.Helper()
	if err := n.st.SetFilesAsk(context.Background(), room, ask); err != nil {
		n.t.Fatal(err)
	}
}

// ApproveSend approves by the terms alone; a person approves through
// Surface.Confirm, which also compares the text shown.
func (f *Files) ApproveSend(ctx context.Context, id, terms string) (Confirmation, error) {
	q, err := f.m.st.GetRequest(ctx, id)
	if err != nil {
		return Confirmation{}, err
	}
	if q.Kind != store.RequestSendFiles {
		return Confirmation{}, &UserError{Code: ErrorTermsChanged, Msg: "not a send with files"}
	}
	return f.approveSend(ctx, q, terms, nil)
}

func (f *Files) declineSend(ctx context.Context, id string) (Confirmation, error) {
	q, err := f.m.st.GetRequest(ctx, id)
	if err != nil {
		return Confirmation{}, err
	}
	return f.confirmSend(ctx, q, sendApproval{})
}

type scriptLink struct {
	wire.FileTransport
	answer func(ctx context.Context, peer string) (*wire.FileReply, error)
	gets   atomic.Int32
}

func (l *scriptLink) GetFile(ctx context.Context, peer string, q wire.FileGet) (*wire.FileReply, error) {
	l.gets.Add(1)
	if r, err := l.answer(ctx, peer); r != nil || err != nil {
		return r, err
	}
	return l.FileTransport.GetFile(ctx, peer, q)
}

func (n *fnode) authorOf(t *testing.T) string {
	t.Helper()
	for id := range n.fn.nodes {
		if id != n.id {
			return id
		}
	}
	t.Fatal("no other machine")
	return ""
}

func (n *fnode) msgOf(t *testing.T, room, sha string) string {
	t.Helper()
	var msgs []string
	if err := n.m.st.View(context.Background(), func(rd *store.Reader) (err error) {
		msgs, err = rd.MessagesListing(room, sha)
		return err
	}); err != nil || len(msgs) != 1 {
		t.Fatal(msgs, err)
	}
	return msgs[0]
}
