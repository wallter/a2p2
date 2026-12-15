package node

// Whether other members can reach this machine (status, net check): the
// asker's side of the dial-back (PROTOCOL 4.7). A machine cannot see from
// inside whether its listener is reachable; a member that dials back to
// it can.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// The answers to "can peers reach this machine?".
const (
	ReachYes     = "yes"
	ReachNo      = "no"
	ReachUnknown = "unknown"
)

// Reach is what this machine knows of whether its members can reach it.
type Reach struct {
	State string `json:"state"` // yes, no or unknown
	// Checked is when a member last answered a dial-back (PROTOCOL 0
	// time); empty if none has.
	Checked string `json:"checked,omitempty"`
	// Reached is the advertised addresses some member reached.
	Reached []string `json:"reached,omitempty"`
	// NotTried is the addresses no answering member would dial for this
	// machine (DialBackResponse.NotTried).
	NotTried []string `json:"not_tried,omitempty"`
	// Saw is the IP addresses members said this machine's requests came
	// from: shown, and never advertised (DESIGN 11).
	Saw []string `json:"saw,omitempty"`
	// NotChecked says, per address family advertised, why it was not
	// checked ("not checked: no member reachable over IPv6").
	NotChecked []string `json:"not_checked,omitempty"`
	// ConnectedIn is the current members whose pinned connection to this
	// machine's listener completed within InboundFor, most recent first.
	// It proves that each reaches the local address it arrived on, and
	// says nothing of the other advertised addresses.
	ConnectedIn []ConnectIn `json:"connected_in,omitempty"`
	Why         string      `json:"why,omitempty"`
}

// ConnectIn is a member's latest pinned connection in: its key as TLS
// proved it, how long ago, and the local address it arrived on.
type ConnectIn struct {
	Node  string `json:"node"`
	AgoS  int64  `json:"ago_s"`
	Local string `json:"local,omitempty"`
}

// DialBackTransport asks peer to dial back to addrs (internal/peer).
type DialBackTransport interface {
	DialBack(ctx context.Context, peer string, addrs []string) (*DialBackResponse, error)
}

// Timing of the automatic check. Variables so tests can shorten them.
var (
	// ReachEvery is the automatic interval for a known result and the
	// minimum between automatic requests to a peer per address family.
	ReachEvery = time.Hour
	// reachFirst is the wait after a run starts (so the first pulls have
	// filled the address book), reachRetry the interval while the result
	// remains unknown.
	reachFirst = 20 * time.Second
	reachRetry = 10 * time.Minute
	// reachAsk is how many members one check asks.
	reachAsk = 3
	// InboundFor is how recent a member's connection in must be for
	// "reachable by peers: yes" on that evidence alone.
	InboundFor = 10 * time.Minute
)

// ReachOpts configure a Reacher.
type ReachOpts struct {
	// Self is this machine's node ID, used to spread checks across peers.
	Self string
	// Members lists each other machine in a room held here once.
	Members func() []string
	// Book orders them: members with an address that completed a pinned
	// handshake first.
	Book *AddrBook
	// Addrs is what this machine advertises from its interfaces: what
	// members are asked to dial.
	Addrs func() []string
	Now   func() time.Time
}

// Reacher keeps the answer up to date for a run with a listener.
type Reacher struct {
	t DialBackTransport
	o ReachOpts

	mu    sync.Mutex
	asked map[string]time.Time // member and family: when last asked
	cur   Reach
	in    map[string]inbound
}

// inbound records the last connection for one machine.
type inbound struct {
	at    time.Time
	local string
}

// NewReacher asks through t.
func NewReacher(t DialBackTransport, o ReachOpts) *Reacher {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Reacher{t: t, o: o, asked: map[string]time.Time{},
		in: map[string]inbound{}, cur: Reach{State: ReachUnknown, Why: "not checked yet"}}
}

// Get is the latest answer.
func (r *Reacher) Get() Reach {
	var members []string
	if r.o.Members != nil {
		members = r.o.Members()
	}
	now := r.o.Now()
	r.mu.Lock()
	c := r.cur
	c.Reached, c.Saw = slices.Clone(c.Reached), slices.Clone(c.Saw)
	c.NotTried, c.NotChecked = slices.Clone(c.NotTried), slices.Clone(c.NotChecked)
	// A current member's connection in within InboundFor: a key that
	// shares no room any more, or one that never did, counts
	// for nothing.
	for _, n := range members {
		in, ok := r.in[n]
		if !ok || now.Sub(in.at) >= InboundFor || in.at.After(now) {
			continue
		}
		if c.ConnectedIn == nil {
			c.ConnectedIn = make([]ConnectIn, 0, min(len(members), len(r.in)))
		}
		c.ConnectedIn = append(c.ConnectedIn, ConnectIn{Node: n, Local: in.local, AgoS: int64(now.Sub(in.at) / time.Second)})
	}
	r.mu.Unlock()
	slices.SortFunc(c.ConnectedIn, func(a, b ConnectIn) int {
		if a.AgoS == b.AgoS {
			return strings.Compare(a.Node, b.Node)
		}
		return cmp.Compare(a.AgoS, b.AgoS)
	})
	if len(c.ConnectedIn) > 0 && c.State != ReachYes {
		ci := c.ConnectedIn[0]
		c.State = ReachYes
		c.Why = core.ShortNode(ci.Node) + " connected in " + agoText(ci.AgoS)
		if len(c.ConnectedIn) > 1 {
			c.Why += fmt.Sprintf(" (and %d more)", len(c.ConnectedIn)-1)
		}
		c.Why += ": a member reaches this machine at the address it used"
		if ci.Local != "" {
			c.Why += " (" + ci.Local + ")"
		}
		c.Why += "; that does not test the other addresses advertised"
	}
	return c
}

func agoText(s int64) string {
	if s < 60 {
		return fmt.Sprintf("%d s ago", s)
	}
	return fmt.Sprintf("%d min ago", s/60)
}

// ConnectedIn records that node completed a pinned connection to this
// machine's listener, arriving on local. Kept in memory only; whether node
// is a member is decided when it is read (Get).
func (r *Reacher) ConnectedIn(node, local string) {
	now := r.o.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.in[node]; !ok && len(r.in) >= maxInbound {
		// The clock can step back or return the same time for every key.
		// Choose an existing entry even when none predates now.
		var old string
		var oldest time.Time
		found := false
		for n, in := range r.in {
			if !found || in.at.Before(oldest) {
				old, oldest, found = n, in.at, true
			}
		}
		delete(r.in, old)
	}
	r.in[node] = inbound{at: now, local: local}
}

// maxInbound bounds the connections in remembered (one per key).
const maxInbound = 1024

// Address families, as a dial-back checks them: a member checks the IP
// address the request came from, so each family is asked over itself.
const (
	FamilyIPv4 = "IPv4"
	FamilyIPv6 = "IPv6"
)

// AddrFamily is the family of a literal ip:port, or "" for anything else
// (a name is never sent in a dial-back).
func AddrFamily(addr string) string {
	ap, ok := literalAddr(addr)
	switch {
	case !ok:
		return ""
	case ap.Addr().Is4():
		return FamilyIPv4
	}
	return FamilyIPv6
}

// Check asks, for each address family this machine advertises, up to
// three of peers that have an address of that family in the book to dial
// back (DESIGN 11). Unless force (a person asked),
// a member asked about a family in the last ReachEvery is not asked again.
// A check that no member answers changes nothing already known.
func (r *Reacher) Check(ctx context.Context, peers []string, force bool) Reach {
	return r.CheckFamilies(ctx, r.candidates(peers), force)
}

// candidates starts at the next node ID and wraps around. With equally
// eligible members each receives at most three requests per family in a
// round. Within a family prefer peers whose first address is verified.
func (r *Reacher) candidates(peers []string) map[string][]string {
	peers = slices.Clone(peers)
	slices.Sort(peers)
	peers = slices.Compact(peers)
	start, _ := slices.BinarySearch(peers, r.o.Self)
	by, rest := map[string][]string{}, map[string][]string{}
	for i := range peers {
		p := peers[(start+i)%len(peers)]
		if p == r.o.Self {
			continue
		}
		if r.o.Book == nil {
			by[FamilyIPv4] = append(by[FamilyIPv4], p)
			by[FamilyIPv6] = append(by[FamilyIPv6], p)
			continue
		}
		seen := map[string]bool{}
		for _, d := range r.o.Book.Dial(p) {
			f := AddrFamily(d.Addr)
			if f == "" || seen[f] {
				continue
			}
			seen[f] = true
			if d.Good {
				by[f] = append(by[f], p)
			} else {
				rest[f] = append(rest[f], p)
			}
		}
	}
	for f, ps := range rest {
		by[f] = append(by[f], ps...)
	}
	return by
}

// CheckFamilies is Check with the members to ask given per family (net
// check: the members it reached over that family).
func (r *Reacher) CheckFamilies(ctx context.Context, by map[string][]string, force bool) Reach {
	all := askList(r.o.Addrs())
	if len(all) == 0 {
		r.set(Reach{State: ReachNo, Why: "this machine advertises no address"}, true)
		return r.Get()
	}
	now := r.o.Now()
	var rd roundResult
	var notChecked []string
	asked := false
	var addrs []string
	for _, f := range []string{FamilyIPv4, FamilyIPv6} {
		fam := slices.DeleteFunc(slices.Clone(all), func(a string) bool { return AddrFamily(a) != f })
		if len(fam) == 0 {
			continue
		}
		var ask []string
		r.mu.Lock()
		for _, p := range by[f] {
			if len(ask) == reachAsk {
				break
			}
			k := p + " " + f
			if last, ok := r.asked[k]; !force && ok && now.Sub(last) < ReachEvery {
				continue
			}
			r.asked[k] = now
			ask = append(ask, p)
		}
		r.mu.Unlock()
		if len(ask) == 0 {
			if len(by[f]) == 0 {
				notChecked = append(notChecked, "not checked: no member reachable over "+f)
			}
			continue
		}
		asked = true
		addrs = append(addrs, fam...)
		rd.merge(r.round(ctx, ask, fam))
	}
	if !asked {
		r.mu.Lock()
		r.cur.NotChecked = notChecked
		r.mu.Unlock()
		return r.Get()
	}
	at := r.o.Now()
	stamp := at.UTC().Format(timeFormat)
	switch {
	case len(rd.reached) > 0:
		r.set(Reach{State: ReachYes, Checked: stamp, Reached: rd.reached, NotTried: rd.notTried, Saw: rd.saw,
			NotChecked: notChecked}, true)
	case len(rd.tried) > 0:
		r.set(Reach{State: ReachNo, Checked: stamp, NotTried: rd.notTried, Saw: rd.saw, NotChecked: notChecked,
			Why: fmt.Sprintf("%d member(s) tried %s and could not connect", len(rd.by), strings.Join(rd.tried, ", "))}, true)
	case len(rd.by) > 0:
		r.set(Reach{State: ReachUnknown, Checked: stamp, NotTried: rd.notTried, Saw: rd.saw, NotChecked: notChecked,
			Why: "the members that answered tried none of " + strings.Join(addrs, ", ") + ": " + NotTriedText}, false)
	default:
		r.set(Reach{State: ReachUnknown, NotChecked: notChecked,
			Why: "no member answered the dial-back: " + strings.Join(rd.failed, "; ")}, false)
	}
	return r.Get()
}

// askList is the advertised addresses, literal ones only, without
// repeats, at most MaxAddrs.
func askList(base []string) []string {
	var out []string
	for _, a := range base {
		if AddrFamily(a) != "" && !slices.Contains(out, a) && len(out) < MaxAddrs {
			out = append(out, a)
		}
	}
	return out
}

// roundResult is what one round of dial-backs gave: who answered, the
// addresses reached, tried (by at least one answering member) and not
// tried (by any), the addresses seen and why others did not answer.
type roundResult struct{ by, reached, tried, notTried, saw, failed []string }

func (a *roundResult) merge(b roundResult) {
	add := func(to *[]string, from []string) {
		for _, x := range from {
			if !slices.Contains(*to, x) {
				*to = append(*to, x)
			}
		}
	}
	add(&a.by, b.by)
	add(&a.reached, b.reached)
	add(&a.tried, b.tried)
	add(&a.notTried, b.notTried)
	add(&a.saw, b.saw)
	a.failed = append(a.failed, b.failed...)
}

// round asks each of peers at once to dial back to addrs.
func (r *Reacher) round(ctx context.Context, peers, addrs []string) roundResult {
	type answer struct {
		peer string
		resp *DialBackResponse
		err  error
	}
	answers := make([]answer, len(peers))
	var wg sync.WaitGroup
	for i, p := range peers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := r.t.DialBack(ctx, p, addrs)
			answers[i] = answer{p, resp, err}
		}()
	}
	wg.Wait()
	var rd roundResult
	add := func(to *[]string, x string) {
		if !slices.Contains(*to, x) {
			*to = append(*to, x)
		}
	}
	for _, a := range answers {
		if a.err != nil {
			rd.failed = append(rd.failed, core.ShortNode(a.peer)+": "+dialBackErrText(a.err))
			continue
		}
		rd.by = append(rd.by, a.peer)
		for _, x := range a.resp.Reached {
			add(&rd.reached, x)
		}
		for _, x := range addrs {
			if !slices.Contains(a.resp.NotTried, x) {
				add(&rd.tried, x)
			}
		}
		if a.resp.Saw != "" {
			add(&rd.saw, a.resp.Saw)
		}
	}
	for _, x := range addrs {
		if len(rd.by) > 0 && !slices.Contains(rd.tried, x) {
			rd.notTried = append(rd.notTried, x)
		}
	}
	return rd
}

// set replaces the answer; one that is not conclusive only replaces
// another that is not.
func (r *Reacher) set(x Reach, conclusive bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if conclusive || r.cur.State == ReachUnknown {
		r.cur = x
	}
}

// dialBackErrText says why a member did not answer, in a few words.
func dialBackErrText(err error) string {
	var pe *PullError
	if errors.As(err, &pe) {
		switch {
		case pe.Status == 404:
			return "it runs an a2p2 without the dial-back"
		case pe.Code == CodeRateLimited:
			return "it asked to wait (rate limited)"
		case pe.Code == CodeNotMember:
			return "it does not count this machine as a member"
		}
		return pe.Code
	}
	return "not reached"
}

// Run checks after the run starts, then every ReachEvery (sooner while
// the result is unknown), until ctx ends.
func (r *Reacher) Run(ctx context.Context) {
	wait := reachFirst
	for {
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		got := r.Check(ctx, r.o.Members(), false)
		wait = ReachEvery
		if got.State == ReachUnknown {
			wait = reachRetry
		}
	}
}
