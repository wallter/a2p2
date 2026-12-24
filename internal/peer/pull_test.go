package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type pullH struct {
	countH
	x     atomic.Pointer[node.Exchange]
	pulls atomic.Int64
	busy  atomic.Bool // answer 429
}

func (h *pullH) OtherVersion(from string) { h.x.Load().OtherVersion(from) }

func (h *pullH) Serve(ctx context.Context, from string, q *wire.PullRequest) (*wire.PullResponse, error) {
	h.pulls.Add(1)
	if h.busy.Load() {
		return nil, &wire.PullError{Status: http.StatusTooManyRequests, Code: wire.CodeRateLimited, RetryAfter: time.Second}
	}
	return h.x.Load().Serve(ctx, from, q)
}

type pm struct {
	t     *testing.T
	name  string
	id    *Identity
	st    *store.Store
	m     *node.Machine
	r     *node.Rooms
	book  *addrbook.Book
	cl    *PullClient
	x     *node.Exchange
	h     *pullH
	addr  string
	agent string
}

func newPM(t *testing.T, name string, listen bool, wrap ...func(net.Listener) net.Listener) *pm {
	t.Helper()
	return newPMOpts(t, name, listen, node.MachineOpts{}, wrap...)
}

func newPMOpts(t *testing.T, name string, listen bool, o node.MachineOpts, wrap ...func(net.Listener) net.Listener) *pm {
	t.Helper()
	id := newID(t)
	st, err := store.OpenTest(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := node.NewMachine(st, id.Key, o)
	r, err := node.OpenRooms(bg, m)
	if err != nil {
		t.Fatal(err)
	}
	p := &pm{t: t, name: name, id: id, st: st, m: m, r: r, book: addrbook.NewBook(), agent: name}
	p.cl = NewPullClient(id, p.book)
	t.Cleanup(p.cl.Close)
	var addrs []string
	if listen {
		p.h = &pullH{}
		var w func(net.Listener) net.Listener
		if len(wrap) > 0 {
			w = wrap[0]
		}
		p.addr = serve(t, id, p.h, w)
		addrs = []string{p.addr}
	}
	p.x = node.NewExchange(r, p.cl, node.ExchangeOpts{Book: p.book, Addrs: func() []string { return addrs }})
	if listen {
		p.h.x.Store(p.x)
	}
	if _, err := m.Register(bg, name); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetLevels(bg, nil, name, store.LevelAll); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *pm) node() string { return p.id.NodeID() }

func (p *pm) knows(o ...*pm) {
	for _, x := range o {
		if x.addr != "" {
			p.book.Learn(x.node(), []string{x.addr}, time.Now())
		}
	}
}

func (p *pm) pull(room string, from *pm, o node.PullOpts) (node.PullStats, error) {
	return p.x.Pull(bg, room, from.node(), o)
}

func (p *pm) mustPull(room string, from *pm, o node.PullOpts) {
	p.t.Helper()
	if _, err := p.pull(room, from, o); err != nil {
		p.t.Fatalf("%s pulls from %s: %v", p.name, from.name, err)
	}
}

func (p *pm) send(room, text string, ask bool) string {
	p.t.Helper()
	s, err := p.m.Send(bg, node.Draft{Room: room, Agent: p.agent, Text: text, AskHandled: ask})
	if err != nil {
		p.t.Fatal(err)
	}
	return s.ID
}

func (p *pm) holds(room, id string) bool {
	p.t.Helper()
	found := false
	err := p.st.View(bg, func(rd *store.Reader) error {
		_, ok, err := rd.Record(room, id)
		found = ok
		return err
	})
	if err != nil {
		p.t.Fatal(err)
	}
	return found
}

func (p *pm) inboxText(room string) []string {
	p.t.Helper()
	v, err := p.m.Inbox(bg, room, p.agent)
	if err != nil {
		p.t.Fatal(err)
	}
	var out []string
	for _, e := range v.Entries {
		out = append(out, e.Text)
	}
	return out
}

type memJoin struct {
	js     *node.JoinServer
	server string
	from   *core.PublicKey
}

func (l memJoin) Join(ctx context.Context, _ []string, check func(string) error, body []byte) (wire.JoinReply, error) {
	if err := check(l.server); err != nil {
		return wire.JoinReply{}, err
	}
	return l.js.Handle(ctx, l.from, l.from.NodeID(), body), nil
}

func group(t *testing.T, admin *pm, others ...*pm) string {
	t.Helper()
	room, err := admin.r.CreateRoom(bg, "team")
	if err != nil {
		t.Fatal(err)
	}
	js := node.NewJoinServer(admin.r)
	for _, o := range others {
		inv, err := admin.r.Invite(bg, room, node.RoleMember, true, []string{"127.0.0.1:1"})
		if err != nil {
			t.Fatal(err)
		}
		j := node.NewJoiner(o.r, memJoin{js: js, server: admin.node(), from: o.id.Key.Public()},
			node.JoinerOpts{Name: o.name, Sleep: noSleep})
		pv, err := j.JoinPreview(bg, inv.Token)
		if err != nil {
			t.Fatalf("%s previews: %v", o.name, err)
		}
		if out, err := j.JoinAccept(bg, inv.Token, pv.ID, 0); err != nil || out.State != wire.JoinStateAccepted {
			t.Fatalf("%s accepts: %+v %v", o.name, out, err)
		}
		qs, err := admin.r.Requests(bg)
		if err != nil || len(qs) != 1 {
			t.Fatalf("requests: %+v %v", qs, err)
		}
		if c, err := admin.r.Confirm(bg, qs[0].ID, true, node.ConfirmOpts{}); err != nil || c.State != store.RequestApproved {
			t.Fatalf("confirm: %+v %v", c, err)
		}
		if os, err := j.Resume(bg, time.Minute); err != nil || len(os) != 1 || os[0].State != wire.JoinStateSigned {
			t.Fatalf("%s resumes: %+v %v", o.name, os, err)
		}
	}
	for _, o := range others {
		o.knows(admin)
		o.mustPull(room, admin, node.PullOpts{})
		if st, _ := o.r.State(room); len(st.Members) != len(others)+1 {
			t.Fatalf("%s members after the first pull: %v", o.name, st.Members)
		}
	}
	return room
}

func within(t *testing.T, what string, cond func() bool) time.Duration {
	t.Helper()
	start := time.Now()
	for !cond() {
		if time.Since(start) > 10*time.Second {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
	return time.Since(start)
}

func runSched(t *testing.T, ps ...*pm) {
	t.Helper()
	ctx, cancel := context.WithCancel(bg)
	done := make(chan struct{}, len(ps))
	for _, p := range ps {
		s := node.NewScheduler(p.x, node.SchedOpts{})
		go func() { s.Run(ctx); done <- struct{}{} }()
	}
	t.Cleanup(func() {
		cancel()
		for range ps {
			<-done
		}
	})
}

func TestOverTLSAMessageReachesThreeMachinesAndItsHandledReportReturns(t *testing.T) {
	t.Parallel()
	a, b, c := newPM(t, "alice", true), newPM(t, "bob", true), newPM(t, "carol", true)
	room := group(t, a, b, c)
	for _, p := range []*pm{a, b, c} {
		p.knows(a, b, c)
	}
	runSched(t, a, b, c)
	warm := a.send(room, "warm up", false)
	within(t, "the first message everywhere", func() bool { return b.holds(room, warm) && c.holds(room, warm) })

	bHeld, cHeld := a.x.NextHold(room, b.node()), a.x.NextHold(room, c.node())
	_ = a.send(room, "warm up again", false)
	<-bHeld
	<-cHeld
	start := time.Now()
	id := a.send(room, "please look", true)
	within(t, "the message everywhere", func() bool { return b.holds(room, id) && c.holds(room, id) })
	t.Logf("a message reached the other two machines in %v", time.Since(start))
	for _, p := range []*pm{b, c} {
		if got := p.inboxText(room); !strings.Contains(strings.Join(got, "|"), "please look") {
			t.Fatalf("%s inbox: %q", p.name, got)
		}
	}
	v, err := c.m.Inbox(bg, room, c.agent)
	if err == nil {
		err = c.m.Showed(bg, room, c.agent, v.Entries, true)
	}
	if err != nil {
		t.Fatal(err)
	}
	var reads []store.Read
	for _, e := range v.Entries {
		reads = append(reads, store.Read{Key: e.Key, Version: e.Version})
	}
	if _, err := c.m.Seen(bg, room, c.agent, reads); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	h, err := c.m.Handled(bg, room, c.agent, id, "")
	if err != nil {
		t.Fatal(err)
	}
	within(t, "the handled report back at the author", func() bool { return a.holds(room, h.ID) })
	t.Logf("the handled report came back in %v", time.Since(start))
}

func TestOverTLSAWaitingPullIsReleasedByAnArrival(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	room := group(t, a, b)
	got := make(chan error, 1)
	var returned atomic.Int64
	held := a.x.NextHold(room, b.node())
	go func() {
		_, err := b.pull(room, a, node.PullOpts{WaitMS: 60000})
		returned.Store(time.Now().UnixNano())
		got <- err
	}()
	<-held
	if returned.Load() != 0 {
		t.Fatal("the waiting pull returned before anything changed")
	}
	sent := time.Now()
	id := a.send(room, "now", false)
	if err := <-got; err != nil {
		t.Fatal(err)
	}
	took := time.Duration(returned.Load() - sent.UnixNano())
	t.Logf("released and applied %v after the write", took)
	if took > time.Second || !b.holds(room, id) {
		t.Fatalf("released after %v, holds %v", took, b.holds(room, id))
	}
}

func TestOverTLSAPeerRemovedWhileItsPullWaitsGetsNotMember(t *testing.T) {
	t.Parallel()
	a, b, c := newPM(t, "alice", true), newPM(t, "bob", false), newPM(t, "carol", false)
	room := group(t, a, b, c)
	got := make(chan error, 1)
	held := a.x.NextHold(room, b.node())
	go func() {
		_, err := b.pull(room, a, node.PullOpts{WaitMS: 60000})
		got <- err
	}()
	<-held
	q, err := a.r.Propose(bg, room, node.Change{Kind: core.EntryRemove, Target: b.node()})
	if err != nil {
		t.Fatal(err)
	}
	if cf, err := a.r.Confirm(bg, q.ID, true, node.ConfirmOpts{}); err != nil || cf.State != store.RequestApproved {
		t.Fatalf("remove: %+v %v", cf, err)
	}
	id := a.send(room, "after the removal", false)
	err = <-got
	var pe *wire.PullError
	if !errors.As(err, &pe) || pe.Status != 403 || pe.Code != wire.CodeNotMember || pe.Detail != "" {
		t.Fatalf("want a bare 403 not_member, got %v", err)
	}
	if b.holds(room, id) {
		t.Fatal("the removed peer got a page")
	}
}

func TestOverTLSAStrangersHandshakeFailsAndItsRequestIsRefused(t *testing.T) {
	t.Parallel()
	a, b, s := newPM(t, "alice", true), newPM(t, "bob", false), newPM(t, "stranger", true)
	room := group(t, a, b)
	forget(b.book, a.node())
	b.book.Replace(a.node(), []string{s.addr}, time.Now())
	_, err := b.pull(room, a, node.PullOpts{})
	var pe *wire.PullError
	if err == nil || errors.As(err, &pe) || !strings.Contains(err.Error(), "expected node") {
		t.Fatalf("want a handshake failure, got %v", err)
	}
	if n := s.h.pulls.Load(); n != 0 {
		t.Fatalf("the stranger was sent %d requests", n)
	}

	s.knows(a)
	q := &wire.PullRequest{V: wire.PullVersion, Room: room, Sum: strings.Repeat("0", 96),
		Log: wire.PullLog{Heads: []string{strings.Repeat("1", 64)}}}
	_, err = s.cl.Pull(bg, a.node(), q)
	if !errors.As(err, &pe) || pe.Status != 403 || pe.Code != wire.CodeNotMember || pe.Detail != "" {
		t.Fatalf("want 403 not_member, got %v", err)
	}
	status, body, _ := rawPost(t, s.id, a, mustBody(t, q), -1)
	if status != 403 || string(body) != `{"error":"not_member"}` {
		t.Fatalf("stranger: %d %s", status, body)
	}
}

func forget(book *addrbook.Book, n string) { book.Keep(func(o string) bool { return o != n }) }

func mustBody(t *testing.T, q *wire.PullRequest) []byte {
	t.Helper()
	b, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func rawPost(t *testing.T, from *Identity, to *pm, body []byte, size int64) (int, []byte, http.Header) {
	t.Helper()
	tr := linkClient(t, from, true).Transport.(*http.Transport)
	defer tr.CloseIdleConnections()
	var rd io.Reader = bytes.NewReader(body)
	if size >= 0 {
		rd = io.LimitReader(zeros{}, size)
	}
	req, err := http.NewRequestWithContext(bg, http.MethodPost, "https://"+to.addr+pathPullV3, rd)
	if err != nil {
		t.Fatal(err)
	}
	if size >= 0 {
		req.ContentLength = size
	}
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.ProtoMajor != 2 {
		t.Fatalf("pull over %s, want HTTP/2", resp.Proto)
	}
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b, resp.Header
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}

func TestOverTLSAnOversizedBodyGets413BeforeItIsRead(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	group(t, a, b)
	before := a.h.pulls.Load()
	status, body, _ := rawPost(t, b.id, a, nil, wire.MaxRequestBytes+1)
	if status != 413 || string(body) != `{"error":"too_large"}` {
		t.Fatalf("oversized: %d %s", status, body)
	}
	if a.h.pulls.Load() != before {
		t.Fatal("the node was handed an oversized body")
	}
}

func TestOverTLSAnOversizedRequestOverItsRateGets413(t *testing.T) {
	set(t, &pullRateBurst, 1)
	set(t, &pullRatePerSec, 0.001)
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	oversized := func(when string) {
		t.Helper()
		if st, body, _ := rawPost(t, b.id, a, nil, wire.MaxRequestBytes+1); st != http.StatusRequestEntityTooLarge || string(body) != `{"error":"too_large"}` {
			t.Fatalf("oversized %s: %d %s; want 413 too_large", when, st, body)
		}
	}
	oversized("first")

	if st, _, _ := rawPost(t, b.id, a, []byte("not json"), -1); st != 400 {
		t.Fatalf("the request after it: %d", st)
	}
	oversized("over the rate")
}

func TestOverTLSMalformedOrNonStrictJSONGets400(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	room := group(t, a, b)
	sum, head := strings.Repeat("0", 96), strings.Repeat("1", 64)
	ok := fmt.Sprintf(`{"v":3,"room":%q,"sum":%q,"log":{"heads":[%q]}}`, room, sum, head)
	if status, _, _ := rawPost(t, b.id, a, []byte(ok), -1); status != 200 && status != 403 {
		t.Fatalf("the well-formed request: %d", status)
	}
	for name, body := range map[string]string{
		"not json":       `{"v":3,`,
		"duplicate key":  fmt.Sprintf(`{"v":3,"v":3,"room":%q,"sum":%q,"log":{"heads":[%q]}}`, room, sum, head),
		"null":           fmt.Sprintf(`{"v":3,"room":%q,"sum":%q,"seen":null,"log":{"heads":[%q]}}`, room, sum, head),
		"present zero":   fmt.Sprintf(`{"v":3,"room":%q,"sum":%q,"wait_ms":0,"log":{"heads":[%q]}}`, room, sum, head),
		"case of a key":  fmt.Sprintf(`{"v":3,"Room":%q,"sum":%q,"log":{"heads":[%q]}}`, room, sum, head),
		"trailing bytes": ok + `{}`,
		"wrong version":  fmt.Sprintf(`{"v":2,"room":%q,"sum":%q,"log":{"heads":[%q]}}`, room, sum, head),
		"bad utf-8":      fmt.Sprintf(`{"v":3,"room":%q,"sum":%q,"x":"\xff","log":{"heads":[%q]}}`, room, sum, head),
		"wait too long":  fmt.Sprintf(`{"v":3,"room":%q,"sum":%q,"wait_ms":60001,"log":{"heads":[%q]}}`, room, sum, head),
	} {
		status, resp, _ := rawPost(t, b.id, a, []byte(body), -1)
		if status != 400 || !strings.HasPrefix(string(resp), `{"error":"bad_request"`) {
			t.Errorf("%s: %d %s", name, status, resp)
		}
	}
}

func TestOverTLSTheRateLimitGives429WithRetryAfter(t *testing.T) {
	set(t, &pullRatePerSec, 0.001)
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	b.knows(a)
	q := &wire.PullRequest{V: wire.PullVersion, Room: "r_" + strings.Repeat("ab", 16), Sum: strings.Repeat("0", 96),
		Log: wire.PullLog{Heads: []string{strings.Repeat("1", 64)}}}
	for i := range 40 {
		_, err := b.cl.Pull(bg, a.node(), q)
		var pe *wire.PullError
		if !errors.As(err, &pe) || pe.Status != http.StatusForbidden || pe.Code != wire.CodeNotMember {
			t.Fatalf("request %d did not reach membership checking: %v", i+1, err)
		}
	}
	_, err := b.cl.Pull(bg, a.node(), q)
	var limited *wire.PullError
	if !errors.As(err, &limited) || limited.Status != http.StatusTooManyRequests ||
		limited.Code != wire.CodeRateLimited || limited.RetryAfter < time.Second {
		t.Fatalf("request 41: want 429 with Retry-After, got %v", err)
	}

	status, rb, hdr := rawPost(t, b.id, a, mustBody(t, q), -1)
	if status != http.StatusTooManyRequests || hdr.Get("Retry-After") == "" || !strings.HasPrefix(string(rb), `{"error":"rate_limited"`) {
		t.Fatalf("raw: want 429 with Retry-After, got %d %s %v", status, rb, hdr)
	}
}

func TestOverTLSAMachineWithNoListenerConvergesThroughItsOwnRequests(t *testing.T) {
	t.Parallel()
	a, c, n := newPM(t, "alice", true), newPM(t, "carol", true), newPM(t, "nomad", false)
	room := group(t, a, c, n)
	if got := n.book.Addrs(c.node()); len(got) != 0 {
		t.Fatalf("n took c's loopback address %v on a's word", got)
	}
	c.knows(a)
	runSched(t, a, c, n)
	fromN := n.send(room, "from the road", false)
	fromA := a.send(room, "from the office", false)
	fromC := c.send(room, "from home", false)
	within(t, "convergence", func() bool {
		for _, p := range []*pm{a, c, n} {
			for _, id := range []string{fromN, fromA, fromC} {
				if !p.holds(room, id) {
					return false
				}
			}
		}
		return true
	})
	if a.book.Addrs(n.node()) != nil || c.book.Addrs(n.node()) != nil {
		t.Fatal("someone learned an address for the machine with no listener")
	}
}

func TestOverTLSAPeerWithADeadFirstAddressIsReachedOnItsSecond(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	room := group(t, a, b)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := ln.Addr().String()
	ln.Close()
	forget(b.book, a.node())
	b.book.Replace(a.node(), []string{dead}, time.Now())
	b.book.Learn(a.node(), []string{a.addr}, time.Now())
	if got := b.book.Addrs(a.node()); got[0] != dead {
		t.Fatalf("addresses: %v", got)
	}
	id := a.send(room, "hello", false)
	b.mustPull(room, a, node.PullOpts{})
	if !b.holds(room, id) {
		t.Fatal("not reached")
	}
	if got := b.book.Addrs(a.node()); got[0] != a.addr {
		t.Fatalf("the address that worked is not first: %v", got)
	}
}

type countListener struct {
	net.Listener
	n *atomic.Int64
}

func (l countListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.n.Add(1)
	}
	return c, err
}

func TestOverTLSWaitingPullsToOnePeerShareOneConnection(t *testing.T) {
	t.Parallel()
	var accepted atomic.Int64
	a := newPM(t, "alice", false)
	a.h = &pullH{}
	a.addr = serve(t, a.id, a.h, func(ln net.Listener) net.Listener { return countListener{ln, &accepted} })
	a.x = node.NewExchange(a.r, a.cl, node.ExchangeOpts{Book: a.book, Addrs: func() []string { return []string{a.addr} }})
	a.h.x.Store(a.x)
	b := newPM(t, "bob", false)
	r1, r2 := group(t, a, b), group(t, a, b)
	errs := make(chan error, 2)
	h1, h2 := a.x.NextHold(r1, b.node()), a.x.NextHold(r2, b.node())
	for _, room := range []string{r1, r2} {
		go func() {
			_, err := b.pull(room, a, node.PullOpts{WaitMS: 60000})
			errs <- err
		}()
	}
	<-h1
	<-h2
	id1, id2 := a.send(r1, "one", false), a.send(r2, "two", false)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if !b.holds(r1, id1) || !b.holds(r2, id2) {
		t.Fatal("not released")
	}
	if n := accepted.Load(); n != 1 {
		t.Fatalf("%d connections, want 1", n)
	}
}

func TestOverTLSTheWriteDeadlineOfAWaitingPullIsItsWaitPlusTheSlack(t *testing.T) {
	a, b := newPM(t, "alice", true), newPM(t, "bob", false)
	room := group(t, a, b)
	old := pullSlack
	t.Cleanup(func() { pullSlack = old })
	pullSlack = 2 * time.Second
	st, err := b.pull(room, a, node.PullOpts{WaitMS: 100})
	if err != nil || st.Same != 1 {
		t.Fatalf("within the deadline: %+v %v", st, err)
	}
	pullSlack = -80 * time.Millisecond
	t0 := time.Now()
	st, err = b.pull(room, a, node.PullOpts{WaitMS: 100})
	var pe *wire.PullError
	if err == nil || errors.As(err, &pe) {
		t.Fatalf("past the deadline: %v %+v %v", err, st, time.Since(t0))
	}
}
