package peer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// switchLn is a pinned address that refuses the handshake (accepts and
// closes) until up, then carries connections to a real pinned listener.
type switchLn struct {
	addr    string
	to      string
	up      atomic.Bool
	accepts atomic.Int32
}

func newSwitchLn(t *testing.T, to string) *switchLn {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	s := &switchLn{addr: ln.Addr().String(), to: to}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.accepts.Add(1)
			if !s.up.Load() {
				c.Close()
				continue
			}
			go func() {
				defer c.Close()
				d, err := net.Dial("tcp", s.to)
				if err != nil {
					return
				}
				defer d.Close()
				var wg sync.WaitGroup
				wg.Add(2)
				go func() { defer wg.Done(); _, _ = io.Copy(d, c); d.(*net.TCPConn).CloseWrite() }()
				go func() { defer wg.Done(); _, _ = io.Copy(c, d); c.(*net.TCPConn).CloseWrite() }()
				wg.Wait()
			}()
		}
	}()
	return s
}

// chooserRig is a requester with a Chooser, and a peer that serves both
// the pinned link (srv, behind sw) and the inspectable link (f) with one
// key.
type chooserRig struct {
	me    *Identity
	book  *node.AddrBook
	pc    *PullClient
	ch    *Chooser
	peer  string
	h     *countH
	sw    *switchLn
	f     *realLink
	addrs []string
}

func newChooserRig(t *testing.T, book *node.AddrBook, o ChooserOpts, link bool) *chooserRig {
	t.Helper()
	srvID := newID(t)
	h := &countH{}
	pinned := serve(t, srvID, h, nil)
	r := &chooserRig{me: newID(t), h: h, peer: srvID.NodeID(), sw: newSwitchLn(t, pinned), f: newRealLink(t, srvID)}
	r.f.member(r.me)
	if book == nil {
		book = node.NewAddrBook()
	}
	r.book = book
	r.addrs = []string{r.sw.addr}
	book.Learn(r.peer, r.addrs, time.Now())
	if rej := book.SetLinkPeers(map[string]string{r.peer: r.f.url}); len(rej) > 0 {
		t.Fatalf("link_peers refused %v", rej)
	}
	r.pc = NewPullClient(r.me, book)
	t.Cleanup(r.pc.Close)
	if link {
		o.Link = NewILinkClient(r.me)
		t.Cleanup(o.Link.Close)
	}
	if o.Prober == nil {
		o.Prober = NewProber(r.me)
	}
	r.ch = NewChooser(r.pc, NewFileClient(r.pc), NewJoinClient(r.me), book, o)
	return r
}

// dueAll makes every peer's next probe due now.
func (c *Chooser) dueAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range c.peers {
		r.nextProbe = time.Time{}
	}
}

// Every pinned address fails: the same pull goes on to the link URL and
// the peer is in fallback; later pulls go to the link without dialling
// pinned; the re-probe finds a pinned address working again and the peer
// is back on pinned at once.
//
// Requirements: N1, N2
func TestPinnedFailureMovesPeerToLinkAndBack(t *testing.T) {
	r := newChooserRig(t, nil, ChooserOpts{}, true)
	if st := r.ch.Status(r.peer); st.Transport != TransportPinned {
		t.Fatalf("starts on %q", st.Transport)
	}
	resp, err := r.ch.Pull(bgCtx, r.peer, opening())
	if err != nil || !resp.Same {
		t.Fatalf("pull: %+v %v", resp, err)
	}
	st := r.ch.Status(r.peer)
	if st.Transport != TransportFallback || st.FallbackSince.IsZero() || st.VerifiedVia != TransportFallback || st.Failure != "" {
		t.Fatalf("status %+v", st)
	}
	dialled := r.sw.accepts.Load()
	for range 3 {
		if _, err := r.ch.Pull(bgCtx, r.peer, opening()); err != nil {
			t.Fatal(err)
		}
	}
	if r.sw.accepts.Load() != dialled {
		t.Fatal("pinned was dialled in fallback")
	}
	// Still failing: the probe notes it, the peer stays on the link.
	r.ch.dueAll()
	r.ch.reprobe(bgCtx)
	if r.sw.accepts.Load() != dialled+1 || r.ch.Status(r.peer).Transport != TransportFallback {
		t.Fatalf("probe: accepts %d, %+v", r.sw.accepts.Load(), r.ch.Status(r.peer))
	}
	// Not due again before its time.
	r.ch.reprobe(bgCtx)
	if r.sw.accepts.Load() != dialled+1 {
		t.Fatal("probed again before 15 minutes")
	}
	r.sw.up.Store(true)
	r.ch.dueAll()
	r.ch.reprobe(bgCtx)
	if st := r.ch.Status(r.peer); st.Transport != TransportPinned {
		t.Fatalf("after a good probe: %+v", st)
	}
	before := r.h.calls.Load()
	if _, err := r.ch.Pull(bgCtx, r.peer, opening()); err != nil {
		t.Fatal(err)
	}
	if r.h.calls.Load() != before+1 {
		t.Fatal("the pull did not go to pinned")
	}
}

// A restart in fallback starts in fallback: the predicate is read from
// the stored rows, so the first pull goes to the link with no pinned
// timeout.
//
// Requirements: N1, N2
func TestPeerStartsOnLinkAfterRestartWhenPinnedFailing(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	book, err := node.LoadAddrBook(bgCtx, st)
	if err != nil {
		t.Fatal(err)
	}
	r := newChooserRig(t, book, ChooserOpts{}, true)
	if _, err := r.ch.Pull(bgCtx, r.peer, opening()); err != nil {
		t.Fatal(err)
	}
	if r.ch.Status(r.peer).Transport != TransportFallback {
		t.Fatal("not in fallback")
	}
	// Restart: a new book from the store, a new Chooser.
	book2, err := node.LoadAddrBook(bgCtx, st)
	if err != nil {
		t.Fatal(err)
	}
	// At start the daemon gives the person's addresses again (SeedBook);
	// loopback test addresses are dialled only as given.
	book2.Learn(r.peer, r.addrs, time.Now())
	book2.SetLinkPeers(map[string]string{r.peer: r.f.url})
	pc := NewPullClient(r.me, book2)
	defer pc.Close()
	link := NewILinkClient(r.me)
	defer link.Close()
	ch := NewChooser(pc, NewFileClient(pc), NewJoinClient(r.me), book2, ChooserOpts{Link: link})
	if got := ch.Status(r.peer); got.Transport != TransportFallback || got.FallbackSince.IsZero() {
		t.Fatalf("after restart: %+v", got)
	}
	dialled := r.sw.accepts.Load()
	if _, err := ch.Pull(bgCtx, r.peer, opening()); err != nil {
		t.Fatal(err)
	}
	if r.sw.accepts.Load() != dialled {
		t.Fatal("pinned dialled after the restart")
	}
}

// refuseH refuses every pull, signed by the pinned session (403).
type refuseH struct{ countH }

func (h *refuseH) Serve(context.Context, string, *node.PullRequest) (*node.PullResponse, error) {
	h.calls.Add(1)
	return nil, &node.PullError{Status: 403, Code: node.CodeNotMember}
}

// Only transport failures move a peer: an authenticated refusal over
// pinned and an address skipped because the dial budget was spent leave
// the peer on pinned, and the link is not dialled.
//
// Requirements: N1, N2
func TestFallbackPredicateIgnoresRefusalsAndSkippedDials(t *testing.T) {
	t.Run("refusal", func(t *testing.T) {
		srvID := newID(t)
		addr := serve(t, srvID, &refuseH{}, nil)
		me := newID(t)
		f := newRealLink(t, srvID)
		book := node.NewAddrBook()
		book.Learn(srvID.NodeID(), []string{addr}, time.Now())
		book.SetLinkPeers(map[string]string{srvID.NodeID(): f.url})
		pc := NewPullClient(me, book)
		defer pc.Close()
		ch := NewChooser(pc, NewFileClient(pc), NewJoinClient(me), book, ChooserOpts{Link: NewILinkClient(me)})
		for range 3 {
			_, err := ch.Pull(bgCtx, srvID.NodeID(), opening())
			var pe *node.PullError
			if !errors.As(err, &pe) || pe.Status != 403 {
				t.Fatalf("err = %v", err)
			}
		}
		st := ch.Status(srvID.NodeID())
		if st.Transport != TransportPinned || f.helloCount() != 0 || st.VerifiedVia != TransportPinned {
			t.Fatalf("status %+v, %d hellos", st, f.helloCount())
		}
	})
	t.Run("skipped dial", func(t *testing.T) {
		r := newChooserRig(t, nil, ChooserOpts{}, true)
		r.pc.dials = newPullLimiter(0, 0) // the unverified-dial budget is spent
		_, err := r.ch.Pull(bgCtx, r.peer, opening())
		if err == nil || IsILinkTransportFailure(err) {
			t.Fatalf("err = %v", err)
		}
		if st := r.ch.Status(r.peer); st.Transport != TransportPinned || r.f.helloCount() != 0 || r.sw.accepts.Load() != 0 {
			t.Fatalf("status %+v, %d hellos, %d dials", st, r.f.helloCount(), r.sw.accepts.Load())
		}
	})
}

// A peer whose pinned addresses never completed a handshake falls back
// too, with the time pinned began failing for the alert; each probe takes
// the address probed least recently and is charged to the
// unverified-dial budget, and with that spent nothing is probed or noted.
//
// Requirements: N1, N2
func TestFallbackFromNeverVerifiedAddressesAlertsAndReprobes(t *testing.T) {
	r := newChooserRig(t, nil, ChooserOpts{}, true)
	sw2 := newSwitchLn(t, r.sw.to)
	r.book.Learn(r.peer, []string{r.sw.addr, sw2.addr}, time.Now())
	if _, err := r.ch.Pull(bgCtx, r.peer, opening()); err != nil {
		t.Fatal(err)
	}
	st := r.ch.Status(r.peer)
	if st.Transport != TransportFallback || st.FallbackSince.IsZero() {
		t.Fatalf("status %+v", st)
	}
	a1, a2 := r.sw.accepts.Load(), sw2.accepts.Load()
	for range 2 {
		r.ch.dueAll()
		r.ch.reprobe(bgCtx)
	}
	if r.sw.accepts.Load() != a1+1 || sw2.accepts.Load() != a2+1 {
		t.Fatalf("probes: %d, %d; want one each", r.sw.accepts.Load()-a1, sw2.accepts.Load()-a2)
	}
	r.pc.dials = newPullLimiter(0, 0)
	r.ch.dueAll()
	r.ch.reprobe(bgCtx)
	if r.sw.accepts.Load() != a1+1 || sw2.accepts.Load() != a2+1 {
		t.Fatal("probed with the dial budget spent")
	}
}

// Transport and reachability are reported apart: on the link only, a
// failing link shows its reason with no verified success; a success then
// clears the reason and records when and over what.
//
// Requirements: N1, N2
func TestChooserReportsTransportAndReachabilitySeparately(t *testing.T) {
	r := newChooserRig(t, nil, ChooserOpts{LinkOnly: true}, true)
	var down atomic.Bool
	down.Store(true)
	r.f.setBefore(func(w http.ResponseWriter, _ *http.Request, _ string) bool {
		if down.Load() {
			unsigned(w, 503, "unavailable")
			return true
		}
		return false
	})
	_, err := r.ch.Pull(bgCtx, r.peer, opening())
	mustLinkErr(t, "down", err)
	st := r.ch.Status(r.peer)
	if st.Transport != TransportLink || st.Failure == "" || !st.Verified.IsZero() {
		t.Fatalf("status %+v", st)
	}
	down.Store(false)
	if _, err := r.ch.Pull(bgCtx, r.peer, opening()); err != nil {
		t.Fatal(err)
	}
	st = r.ch.Status(r.peer)
	if st.Transport != TransportLink || st.Failure != "" || st.Verified.IsZero() || st.VerifiedVia != TransportLink {
		t.Fatalf("status %+v", st)
	}
	if r.sw.accepts.Load() != 0 {
		t.Fatal("pinned dialled with the link only")
	}
	r.ch.dueAll()
	r.ch.reprobe(bgCtx)
	if r.sw.accepts.Load() != 0 {
		t.Fatal("pinned probed with the link only")
	}
}

// Without a link decision the Chooser is the pinned clients alone: a link
// URL a person gave is not dialled, for pulls or joins.
//
// Requirements: N1, N2
func TestChooserWithoutLinkDecisionIsPinnedAlone(t *testing.T) {
	r := newChooserRig(t, nil, ChooserOpts{}, false)
	for range 2 {
		if _, err := r.ch.Pull(bgCtx, r.peer, opening()); err == nil {
			t.Fatal("pull over a failing pinned address succeeded")
		}
	}
	_, err := r.ch.Join(WithJoinServer(bgCtx, r.peer), []string{r.f.url}, func(string) error { return nil }, []byte(`{"v":3}`))
	if err == nil || r.f.helloCount() != 0 {
		t.Fatalf("join: %v, %d hellos", err, r.f.helloCount())
	}
	if st := r.ch.Status(r.peer); st.Transport != TransportPinned {
		t.Fatalf("status %+v", st)
	}
	if r.ch.CanDial(r.peer) != r.ch.files.CanDial(r.peer) {
		t.Fatal("CanDial differs from the pinned file client's")
	}
}

// A join tries the pinned addresses first, then the link URL; a key
// check that fails stops it before anything is sent; with the link only,
// pinned addresses are not tried.
//
// Requirements: T2, T3
func TestChooserJoinPinnedThenLinkURL(t *testing.T) {
	r := newChooserRig(t, nil, ChooserOpts{}, true)
	addrs := []string{r.sw.addr, r.f.url}
	ctx := WithJoinServer(bgCtx, r.peer)
	rp, err := r.ch.Join(ctx, addrs, func(string) error { return nil }, []byte(`{"v":3}`))
	if err != nil || rp.Status != 200 || r.sw.accepts.Load() != 1 {
		t.Fatalf("join: %+v %v, %d pinned dials", rp, err, r.sw.accepts.Load())
	}
	_, err = r.ch.Join(ctx, []string{r.f.url}, func(string) error { return node.ErrWrongKey }, []byte(`{"v":3}`))
	if !errors.Is(err, node.ErrWrongKey) {
		t.Fatalf("wrong key: %v", err)
	}
	if _, err := r.ch.Join(bgCtx, []string{r.f.url}, func(string) error { return nil }, []byte(`{"v":3}`)); !errors.Is(err, ErrLinkJoinNoServer) {
		t.Fatalf("no server id: %v", err)
	}
	lo := newChooserRig(t, nil, ChooserOpts{LinkOnly: true}, true)
	if _, err := lo.ch.Join(WithJoinServer(bgCtx, lo.peer), []string{lo.sw.addr, lo.f.url}, func(string) error { return nil }, []byte(`{"v":3}`)); err != nil {
		t.Fatal(err)
	}
	if lo.sw.accepts.Load() != 0 {
		t.Fatal("pinned dialled for a link-only join")
	}
}

// Files follow the same predicate: in fallback a fetch and an upload go
// to the link URL.
//
// Requirements: N1, N2
func TestChooserFilesFollowThePredicate(t *testing.T) {
	r := newChooserRig(t, nil, ChooserOpts{}, true)
	data := []byte("hello, file")
	r.f.h.setFile(data)
	if _, err := r.ch.Pull(bgCtx, r.peer, opening()); err != nil {
		t.Fatal(err)
	}
	if !r.ch.CanDial(r.peer) {
		t.Fatal("CanDial false in fallback")
	}
	rep, err := r.ch.GetFile(bgCtx, r.peer, node.FileGet{Room: tRoom, Msg: tMsg, SHA384: core.HashHex(data)})
	if err != nil || rep.Status != 200 {
		t.Fatalf("get: %+v %v", rep, err)
	}
	rep.Body.Close()
	st, have, err := r.ch.PutFile(bgCtx, r.peer, putOf(data), bytes.NewReader(data))
	if err != nil || st != 200 || have != int64(len(data)) {
		t.Fatalf("put: %d %d %v", st, have, err)
	}
}

// With the link only and no link URL a person gave for the peer, nothing
// is dialled: not the pinned addresses either.
//
// Requirements: N1, N2
func TestChooserLinkOnlyWithoutLinkURLDialsNothing(t *testing.T) {
	r := newChooserRig(t, nil, ChooserOpts{LinkOnly: true}, true)
	r.book.SetLinkPeers(nil)
	_, err := r.ch.Pull(bgCtx, r.peer, opening())
	mustLinkErr(t, "no link URL", err)
	if _, err := r.ch.GetFile(bgCtx, r.peer, node.FileGet{Room: tRoom, Msg: tMsg, SHA384: core.HashHex([]byte("a"))}); err == nil {
		t.Fatal("a fetch with no link URL")
	}
	if r.ch.CanDial(r.peer) || r.sw.accepts.Load() != 0 || r.f.helloCount() != 0 {
		t.Fatalf("CanDial %v, %d pinned dials, %d hellos", r.ch.CanDial(r.peer), r.sw.accepts.Load(), r.f.helloCount())
	}
}

// A re-probe in fallback dials a pinned address as a pull would: a name
// another member gave that now resolves only to loopback is looked up
// and not dialled.
//
// Requirements: N1, N2
func TestReprobeOfAMembersNameFollowsTheAddressRule(t *testing.T) {
	r := newChooserRig(t, nil, ChooserOpts{}, true)
	trap := newSwitchLn(t, r.sw.to)
	_, port, _ := net.SplitHostPort(trap.addr)
	name := "peer.example:" + port
	r.book.Heard(r.peer, []string{name}, time.Now())
	r.pc.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	if _, err := r.ch.Pull(bgCtx, r.peer, opening()); err != nil {
		t.Fatal(err)
	}
	if st := r.ch.Status(r.peer); st.Transport != TransportFallback {
		t.Fatalf("status %+v", st)
	}
	for range 3 {
		r.ch.dueAll()
		r.ch.reprobe(bgCtx)
	}
	if trap.accepts.Load() != 0 {
		t.Fatal("the probe dialled loopback for a member's name")
	}
	if r.sw.accepts.Load() < 2 {
		t.Fatal("the person's address was not probed")
	}
}
