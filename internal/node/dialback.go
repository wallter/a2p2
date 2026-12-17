package node

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

var (
	MaxDialBackBody int64 = 4 << 10

	DialBackTimeout = 3 * time.Second

	dialBackPeerBurst = 4.0
	dialBackPeerEvery = 10 * time.Minute

	dialBackAllBurst   = 16.0
	dialBackAllEvery   = 10 * time.Second
	dialBackConcurrent = 4
)

type DialBackRequest struct {
	V     int      `json:"v"`
	Addrs []string `json:"addrs"`
}

type DialBackResponse struct {
	V        int      `json:"v"`
	Reached  []string `json:"reached,omitempty"`
	NotTried []string `json:"not_tried,omitempty"`
	Saw      string   `json:"saw,omitempty"`
}

const NotTriedText = "a member dials only the address the request came from, on at most two ports"

const dialBackPorts = 2

var (
	dialBackRequestFields  = []string{"v", "addrs"}
	dialBackResponseFields = []string{"v", "reached", "not_tried", "saw"}
	dialBackRequestShape   = shape{"v": nil, "addrs": nil}
	dialBackResponseShape  = shape{"v": nil, "reached": nil, "not_tried": nil, "saw": nil}
)

func DecodeDialBackRequest(body []byte) (*DialBackRequest, *PullError) {
	var q DialBackRequest
	if !strictPull(body, dialBackRequestFields, dialBackRequestShape) || json.Unmarshal(body, &q) != nil {
		return nil, badRequest("not strict json")
	}
	if q.V != PullVersion {
		return nil, badRequest("v")
	}
	if len(q.Addrs) == 0 || len(q.Addrs) > MaxAddrs {
		return nil, badRequest("addrs")
	}
	seen := map[netip.AddrPort]bool{}
	for _, a := range q.Addrs {
		ap, ok := literalAddr(a)
		if !ok || seen[ap] {
			return nil, badRequest("addrs")
		}
		seen[ap] = true
	}
	return &q, nil
}

func DecodeDialBackResponse(body []byte, asked []string) (*DialBackResponse, error) {
	var r DialBackResponse
	if !strictPull(body, dialBackResponseFields, dialBackResponseShape) || json.Unmarshal(body, &r) != nil ||
		r.V != PullVersion || len(r.Reached)+len(r.NotTried) > len(asked) {
		return nil, errNotStrictResponse
	}
	for _, a := range append(slices.Clone(r.Reached), r.NotTried...) {
		if !slices.Contains(asked, a) {
			return nil, errNotStrictResponse
		}
	}
	for _, a := range r.NotTried {
		if slices.Contains(r.Reached, a) {
			return nil, errNotStrictResponse
		}
	}
	if r.Saw != "" {
		ip, err := netip.ParseAddr(r.Saw)
		if err != nil || ip.Zone() != "" || len(r.Saw) > MaxAddrBytes {
			return nil, errNotStrictResponse
		}
		r.Saw = ip.Unmap().String()
	}
	return &r, nil
}

func literalAddr(a string) (netip.AddrPort, bool) {
	if a == "" || len(a) > MaxAddrBytes {
		return netip.AddrPort{}, false
	}
	host, port, err := net.SplitHostPort(a)
	if err != nil {
		return netip.AddrPort{}, false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" {
		return netip.AddrPort{}, false
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 || strconv.Itoa(p) != port {
		return netip.AddrPort{}, false
	}
	return netip.AddrPortFrom(ip.Unmap(), uint16(p)), true
}

type Handshaker interface {
	Handshake(ctx context.Context, addr, key string) bool
}

type DialBackServer struct {
	r   *Rooms
	hs  Handshaker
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

func NewDialBackServer(r *Rooms, hs Handshaker) *DialBackServer {
	return &DialBackServer{r: r, hs: hs, now: r.m.now, per: map[string]*tokens{}}
}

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

func (s *DialBackServer) MayAsk(from string) *PullError {
	if !core.ValidNode(from) || !s.r.SharesRoom(from) {
		return pullErr(403, CodeNotMember, "")
	}
	return nil
}

func (s *DialBackServer) DialBack(ctx context.Context, from, source string, q *DialBackRequest) (*DialBackResponse, *PullError) {
	if perr := s.MayAsk(from); perr != nil {
		return nil, perr
	}
	if perr := s.enter(from); perr != nil {
		return nil, perr
	}
	defer s.leave()
	src, _ := netip.ParseAddrPort(source)
	srcIP := src.Addr().Unmap()
	ctx, cancel := context.WithTimeout(ctx, DialBackTimeout)
	defer cancel()
	ok := make([]bool, len(q.Addrs))
	tried := make([]bool, len(q.Addrs))
	var wg sync.WaitGroup
	ports := 0
	for i, a := range q.Addrs {

		ap, valid := literalAddr(a)
		if !valid || ap.Addr() != srcIP || ports == dialBackPorts ||
			!RemoteAddrOK(ap.String()) && !(s.LoopbackForTests && srcIP.IsLoopback() && remotePortOK(int(ap.Port()))) {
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
	resp := &DialBackResponse{V: PullVersion}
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

func (s *DialBackServer) enter(from string) *PullError {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	limited := func(wait time.Duration) *PullError {
		e := pullErr(429, CodeRateLimited, "dialback")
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
