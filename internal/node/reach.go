// Whether other computers can connect to this one. Whether this one can reach
// them is netcheck.go.

package node

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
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

var (
	ReachEvery = time.Hour

	reachFirst = 20 * time.Second
	reachRetry = 10 * time.Minute

	reachAsk = 3

	InboundFor = 10 * time.Minute
)

// timeFormat is how a time is written in an answer of the local interface.
const timeFormat = "2006-01-02T15:04:05.000Z"

type ReachOpts struct {
	Self string

	Members func() []string

	Book *addrbook.Book

	Addrs func() []string
	Now   func() time.Time
}

type Reacher struct {
	t wire.DialBackTransport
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

func NewReacher(t wire.DialBackTransport, o ReachOpts) *Reacher {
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
