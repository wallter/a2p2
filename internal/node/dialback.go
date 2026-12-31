package node

import (
	"context"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

var (
	dialBackPeerBurst = 4.0
	dialBackPeerEvery = 10 * time.Minute

	dialBackAllBurst   = 16.0
	dialBackAllEvery   = 10 * time.Second
	dialBackConcurrent = 4
)

const NotTriedText = "a member dials only the address the request came from, on at most two ports"

const dialBackPorts = 2

type DialBackServer struct {
	r   *Rooms
	hs  wire.Handshaker
	now func() time.Time

	LoopbackForTests bool

	mu   sync.Mutex
	per  map[string]*tokens
	all  tokens
	busy int
}

type tokens struct {
	n    float64
	last time.Time
}

func (t *tokens) take(now time.Time, burst float64, every time.Duration) (bool, time.Duration) {
	if t.last.IsZero() {
		t.n, t.last = burst, now
	}
	t.n = min(burst, t.n+float64(now.Sub(t.last))/float64(every))
	t.last = now
	if t.n < 1 {
		return false, time.Duration((1 - t.n) * float64(every))
	}
	t.n--
	return true, 0
}

func (t *tokens) waitN(now time.Time, n, burst float64, every time.Duration) time.Duration {
	have := burst
	if !t.last.IsZero() {
		have = min(burst, t.n+float64(now.Sub(t.last))/float64(every))
	}
	if have >= n {
		return 0
	}
	return time.Duration((n - have) * float64(every))
}

func (t *tokens) takeN(now time.Time, n, burst float64, every time.Duration) {
	if t.last.IsZero() {
		t.n, t.last = burst, now
	}
	t.n = min(burst, t.n+float64(now.Sub(t.last))/float64(every))
	t.last = now
	t.n -= n
}

func (t *tokens) full(now time.Time, burst float64, every time.Duration) bool {
	return t.last.IsZero() || t.n+float64(now.Sub(t.last))/float64(every) >= burst
}

const maxDialBackPeers = 1024

func NewDialBackServer(r *Rooms, hs wire.Handshaker) *DialBackServer {
	return &DialBackServer{r: r, hs: hs, now: r.m.now, per: map[string]*tokens{}}
}

// SharesRoom is the peer discovery check. A peer in a room held here
// can still have news of our membership after we have been removed.
func (r *Rooms) SharesRoom(node string) bool {
	if node == r.m.ID {
		return false
	}
	r.smu.Lock()
	defer r.smu.Unlock()
	for _, st := range r.states {
		if slices.Contains(st.Members, node) {
			return true
		}
	}
	return false
}

// A grant needs both computers in the same room. During publication the
// membership in memory can still be the one from before the commit.
func (r *Rooms) sharesGrantRoom(node string) bool {
	if node == r.m.ID {
		return false
	}
	var publishing []string
	r.smu.Lock()
	for room, st := range r.states {
		if !slices.Contains(st.Members, node) || !slices.Contains(st.Members, r.m.ID) {
			continue
		}
		if p := r.pubs[room]; p != nil && p.wait != nil {
			publishing = append(publishing, room)
			continue
		}
		r.smu.Unlock()
		return true
	}
	r.smu.Unlock()

	// Never hold smu while reading the store. A third member joining
	// must not cause an unrelated grant to appear revoked.
	for _, room := range publishing {
		ms, err := r.m.st.RoomMembers(context.Background(), room)
		if err != nil {
			continue
		}
		var self, peer bool
		for _, m := range ms {
			if m.Member {
				self = self || m.Node == r.m.ID
				peer = peer || m.Node == node
			}
		}
		if self && peer {
			return true
		}
	}
	return false
}

func (r *Rooms) OtherMembers() []string {
	var seen map[string]struct{}
	r.mu.Lock()
	for _, rl := range r.rooms {
		if seen == nil {
			seen = make(map[string]struct{}, len(rl.st.Members))
		}
		for _, n := range rl.st.Members {
			seen[n] = struct{}{}
		}
	}
	r.mu.Unlock()
	delete(seen, r.m.ID)
	return sortedIDs(seen)
}

func (s *DialBackServer) MayAsk(from string) *wire.PullError {
	if !core.ValidNode(from) || !s.r.SharesRoom(from) {
		return wire.Refuse(403, wire.CodeNotMember, "")
	}
	return nil
}

func (s *DialBackServer) DialBack(ctx context.Context, from, source string, q *wire.DialBackRequest) (*wire.DialBackResponse, *wire.PullError) {
	if perr := s.MayAsk(from); perr != nil {
		return nil, perr
	}
	if perr := s.enter(from); perr != nil {
		return nil, perr
	}
	defer s.leave()
	src, _ := netip.ParseAddrPort(source)
	srcIP := src.Addr().Unmap()
	ctx, cancel := context.WithTimeout(ctx, wire.DialBackTimeout)
	defer cancel()
	ok := make([]bool, len(q.Addrs))
	tried := make([]bool, len(q.Addrs))
	var wg sync.WaitGroup
	ports := 0
	for i, a := range q.Addrs {

		ap, valid := wire.LiteralAddr(a)
		if !valid || ap.Addr() != srcIP || ports == dialBackPorts ||
			!addrbook.RemoteAddrOK(ap.String()) && !(s.LoopbackForTests && srcIP.IsLoopback() && addrbook.RemotePortOK(int(ap.Port()))) {
			continue
		}
		ports++
		tried[i] = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok[i] = s.hs.Handshake(ctx, ap.String(), from)
		}()
	}
	wg.Wait()
	resp := &wire.DialBackResponse{V: wire.PullVersion}
	n := 0
	for i, a := range q.Addrs {
		switch {
		case ok[i]:
			resp.Reached = append(resp.Reached, a)
		case !tried[i]:
			resp.NotTried = append(resp.NotTried, a)
		}
		if tried[i] {
			n++
		}
	}

	if len(resp.Reached) < n {
		<-ctx.Done()
	}
	if src.IsValid() {
		resp.Saw = srcIP.String()
	}
	return resp, nil
}

func (s *DialBackServer) enter(from string) *wire.PullError {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	limited := func(wait time.Duration) *wire.PullError {
		e := wire.Refuse(429, wire.CodeRateLimited, "dialback")
		e.RetryAfter = max(wait, time.Second)
		return e
	}
	if s.busy >= dialBackConcurrent {
		return limited(time.Second)
	}
	t := s.per[from]
	if t == nil {
		if len(s.per) >= maxDialBackPeers {
			for k, o := range s.per {
				if o.n+float64(now.Sub(o.last))/float64(dialBackPeerEvery) >= dialBackPeerBurst {
					delete(s.per, k)
				}
			}
		}
		if len(s.per) >= maxDialBackPeers {
			return limited(dialBackPeerEvery)
		}
		t = &tokens{}
		s.per[from] = t
	}

	probe := *t
	if ok, wait := probe.take(now, dialBackPeerBurst, dialBackPeerEvery); !ok {
		*t = probe
		return limited(wait)
	}
	if ok, wait := s.all.take(now, dialBackAllBurst, dialBackAllEvery); !ok {
		return limited(wait)
	}
	*t = probe
	s.busy++
	return nil
}

func (s *DialBackServer) leave() {
	s.mu.Lock()
	s.busy--
	s.mu.Unlock()
}
