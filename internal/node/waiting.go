package node

import (
	"context"
	"slices"
	"sync/atomic"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

func (x *Exchange) hold(ctx context.Context, peer string, q *PullRequest, b *built) (*built, error) {
	key := [2]string{q.Room, peer}
	mine := make(chan struct{})
	x.mu.Lock()
	if x.isClosed() {
		x.mu.Unlock()
		return nil, pullErr(503, CodeUnavailable, "closing")
	}
	if old := x.waiting[key]; old != nil {
		close(old)
	}
	x.waiting[key] = mine
	notify := x.nextHold[key]
	delete(x.nextHold, key)
	x.mu.Unlock()
	if f, _ := ctx.Value(holdNoticeKey{}).(func()); f != nil {
		f()
	}

	for _, c := range notify {
		close(c)
	}
	defer func() {
		x.mu.Lock()
		if x.waiting[key] == mine {
			delete(x.waiting, key)
		}
		x.mu.Unlock()
	}()
	timeout := x.after(time.Duration(q.WaitMS) * time.Millisecond)
	for {

		wake := x.r.m.wakes.wait(q.Room)
		nb, still, err := x.stillSame(ctx, peer, q, b)
		if err != nil {
			return nil, err
		}
		b = nb
		if !still {
			return b, nil
		}
		select {
		case <-wake:
		case <-timeout:
			return b, nil
		case <-mine:
			return b, nil
		case <-x.closed:
			return nil, pullErr(503, CodeUnavailable, "closing")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

type holdNoticeKey struct{}

func WithHoldNotice(ctx context.Context, f func()) context.Context {
	return context.WithValue(ctx, holdNoticeKey{}, f)
}

func (x *Exchange) NextHold(room, peer string) <-chan struct{} {
	c := make(chan struct{})
	x.mu.Lock()
	defer x.mu.Unlock()
	key := [2]string{room, peer}
	x.nextHold[key] = append(x.nextHold[key], c)
	return c
}

func (x *Exchange) Close() {
	x.closing.Do(func() { close(x.closed) })
}

func (x *Exchange) isClosed() bool {
	select {
	case <-x.closed:
		return true
	default:
		return false
	}
}

func (x *Exchange) stillSame(ctx context.Context, peer string, q *PullRequest, b *built) (*built, bool, error) {
	r := x.r
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[q.Room]
	if rl == nil || rl != b.rl || rl.gen != b.gen || !slices.Contains(rl.st.Members, peer) {
		return b, false, nil
	}
	if r.m.st.Changes() == b.ver {
		return b, true, nil
	}
	nb, err := x.respond(ctx, rl, peer, q, served{needDigests: b.sv.needDigests})
	if err != nil {
		return nil, false, unavailable(err)
	}

	return nb, nb.resp.Same && (x.files == nil || !x.files.wantsDue(ctx, q.Room, peer)), nil
}

func (x *Exchange) pullStoppable(ctx context.Context, peer string, q *PullRequest, stop <-chan struct{}) (*PullResponse, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var stopped atomic.Bool
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-stop:
			stopped.Store(true)
			cancel()
		case <-done:
		}
	}()
	resp, err := x.t.Pull(ctx, peer, q)
	if err != nil && stopped.Load() {
		return nil, ErrWaitStopped
	}
	return resp, err
}

func (x *Exchange) learnPeers(room, from string, ps []PullPeer) {
	if x.book == nil || len(ps) == 0 {
		return
	}
	x.r.mu.Lock()
	var members []string
	if rl := x.r.rooms[room]; rl != nil {
		members = rl.st.Members
	}
	x.r.mu.Unlock()
	now := x.r.m.now()
	for _, p := range ps {
		if p.Node == x.r.m.ID || p.Node == from || !slices.Contains(members, p.Node) {
			continue
		}
		seen, _ := peerSeen(p.Seen)
		if seen.After(now) {
			seen = now
		}
		x.book.Listed(p.Node, p.Addrs, seen)
	}
}

const askPeersEvery = time.Hour

func (x *Exchange) wantPeers(rl *roomLog, peer string, now time.Time) bool {
	if x.book == nil {
		return false
	}
	missing := false
	for _, n := range rl.st.Members {
		if n != x.r.m.ID && n != peer && len(x.book.Addrs(n)) == 0 {
			missing = true
		}
	}
	key := [2]string{rl.id, peer}
	x.mu.Lock()
	defer x.mu.Unlock()
	last, ok := x.asked[key]
	if !missing && ok && now.Sub(last) < askPeersEvery && !now.Before(last) {
		return false
	}
	x.asked[key] = now
	return true
}

func validPeer(p PullPeer) bool {
	if !core.ValidNode(p.Node) || len(p.Addrs) == 0 || len(p.Addrs) > MaxAddrs {
		return false
	}
	for _, a := range p.Addrs {
		if a == "" || len(a) > MaxAddrBytes {
			return false
		}
	}
	_, ok := peerSeen(p.Seen)
	return ok
}

func peerSeen(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, true
	}
	t, err := time.Parse(timeFormat, s)
	return t, err == nil && t.UTC().Format(timeFormat) == s
}
