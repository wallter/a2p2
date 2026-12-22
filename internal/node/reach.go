package node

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

const (
	ReachYes     = "yes"
	ReachNo      = "no"
	ReachUnknown = "unknown"
)

type Reach struct {
	State string `json:"state"`

	Checked string `json:"checked,omitempty"`

	Reached []string `json:"reached,omitempty"`

	NotTried []string `json:"not_tried,omitempty"`

	Saw []string `json:"saw,omitempty"`

	NotChecked []string `json:"not_checked,omitempty"`

	ConnectedIn []ConnectIn `json:"connected_in,omitempty"`
	Why         string      `json:"why,omitempty"`
}

type ConnectIn struct {
	Node  string `json:"node"`
	AgoS  int64  `json:"ago_s"`
	Local string `json:"local,omitempty"`
}

type DialBackTransport interface {
	DialBack(ctx context.Context, peer string, addrs []string) (*DialBackResponse, error)
}

var (
	ReachEvery = time.Hour

	reachFirst = 20 * time.Second
	reachRetry = 10 * time.Minute

	reachAsk = 3

	InboundFor = 10 * time.Minute
)

type ReachOpts struct {
	Self string

	Members func() []string

	Book *AddrBook

	Addrs func() []string
	Now   func() time.Time
}

type Reacher struct {
	t DialBackTransport
	o ReachOpts

	mu    sync.Mutex
	asked map[string]time.Time

	silent map[string]time.Time
	cur    Reach
	from   time.Time
	in     map[string]inbound
}

type inbound struct {
	at    time.Time
	local string
}

func NewReacher(t DialBackTransport, o ReachOpts) *Reacher {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Reacher{t: t, o: o, asked: map[string]time.Time{}, silent: map[string]time.Time{},
		in: map[string]inbound{}, cur: Reach{State: ReachUnknown, Why: "not checked yet"}}
}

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

func (r *Reacher) ConnectedIn(node, local string) {
	now := r.o.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.in[node]; !ok && len(r.in) >= maxInbound {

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

const maxInbound = 1024

const (
	FamilyIPv4 = "IPv4"
	FamilyIPv6 = "IPv6"
)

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

func (r *Reacher) Check(ctx context.Context, peers []string, force bool) Reach {
	return r.CheckFamilies(ctx, r.candidates(peers), force)
}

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

func (r *Reacher) CheckFamilies(ctx context.Context, by map[string][]string, force bool) Reach {
	all := askList(r.o.Addrs())
	if len(all) == 0 {
		r.set(Reach{State: ReachNo, Why: "this machine advertises no address"}, true, r.o.Now())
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
		peers := slices.Clone(by[f])
		slices.SortStableFunc(peers, func(p, q string) int { return r.silent[p+" "+f].Compare(r.silent[q+" "+f]) })
		for _, p := range peers {
			if len(ask) == reachAsk {
				break
			}
			k, every := p+" "+f, ReachEvery
			if !r.silent[k].IsZero() {
				every = reachRetry
			}
			if last, ok := r.asked[k]; !force && ok && now.Sub(last) < every {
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
		got := r.round(ctx, ask, fam)
		r.mu.Lock()
		for _, p := range ask {
			if r.asked[p+" "+f].After(now) {
				continue
			}
			if slices.Contains(got.by, p) {
				delete(r.silent, p+" "+f)
			} else {
				r.silent[p+" "+f] = now
			}
		}
		r.mu.Unlock()
		rd.merge(got)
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
			NotChecked: notChecked}, true, now)
	case len(rd.tried) > 0:
		r.set(Reach{State: ReachNo, Checked: stamp, NotTried: rd.notTried, Saw: rd.saw, NotChecked: notChecked,
			Why: fmt.Sprintf("%d member(s) tried %s and could not connect", len(rd.by), strings.Join(rd.tried, ", "))}, true, now)
	case len(rd.by) > 0:
		r.set(Reach{State: ReachUnknown, Checked: stamp, NotTried: rd.notTried, Saw: rd.saw, NotChecked: notChecked,
			Why: "the members that answered tried none of " + strings.Join(addrs, ", ") + ": " + NotTriedText}, false, now)
	default:
		r.set(Reach{State: ReachUnknown, NotChecked: notChecked,
			Why: "no member answered the dial-back: " + strings.Join(rd.failed, "; ")}, false, now)
	}
	return r.Get()
}

func askList(base []string) []string {
	var out []string
	for _, a := range base {
		if AddrFamily(a) != "" && !slices.Contains(out, a) && len(out) < MaxAddrs {
			out = append(out, a)
		}
	}
	return out
}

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

func (r *Reacher) set(x Reach, conclusive bool, from time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if conclusive {
		if from.Before(r.from) {
			return
		}
		r.from = from
	}
	if conclusive || r.cur.State == ReachUnknown {
		r.cur = x
	}
}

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
