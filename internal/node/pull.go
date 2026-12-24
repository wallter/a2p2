package node

import (
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/wire"
)

var ErrPeerNotMember = &UserError{"the peer is not a member of the room here", ErrorNotAllowed}

type ExchangeOpts struct {
	PageLimit  int
	OfferLimit int

	Book *addrbook.Book

	Addrs func() []string

	After func(time.Duration) <-chan time.Time
}

type Exchange struct {
	maxResponseBytes int
	maxRequests      int
	r                *Rooms
	t                wire.PullTransport
	pageLimit        int
	offerLimit       int
	book             *addrbook.Book
	addrs            func() []string
	after            func(time.Duration) <-chan time.Time
	files            *Files
	budget           *pullBudget
	helpers          *verifyHelpers

	mu      sync.Mutex
	refused map[[2]string]*refusal
	heard   map[[2]string][]string
	seen    map[[2]string]seenSums

	resume  map[[2]string]string
	carries map[[2]string]carried

	evidence map[[2]string]map[string]bool
	pages    map[[2]string]*pageMemory

	made   int64
	latest map[[2]string]int64

	waiting map[[2]string]chan struct{}

	asked map[[2]string]time.Time

	lastEx    map[[2]string]time.Time
	strangers tokens

	strangerBy   map[string]*tokens
	strangerBusy int

	nextHold map[[2]string][]chan struct{}
	known    map[[2]string]peerHas // what a push to a waiting peer may leave out
	closed   chan struct{}
	closing  sync.Once

	atRelease func(room, peer string, q *wire.PullRequest)

	OnContact func(peer string)
	withhold  func(id string) bool
}

type peerResetter interface{ ResetPeers() }

func (x *Exchange) ResetTransport() {
	if t, ok := x.t.(peerResetter); ok {
		t.ResetPeers()
	}
}

func NewExchange(r *Rooms, t wire.PullTransport, o ExchangeOpts) *Exchange {
	x := &Exchange{helpers: newVerifyHelpers(), maxRequests: pullMaxRequests, maxResponseBytes: wire.MaxResponseBytes, r: r, t: t, pageLimit: o.PageLimit, offerLimit: o.OfferLimit, refused: map[[2]string]*refusal{},
		heard: map[[2]string][]string{}, seen: map[[2]string]seenSums{}, resume: map[[2]string]string{}, carries: map[[2]string]carried{}, latest: map[[2]string]int64{},
		evidence: map[[2]string]map[string]bool{}, pages: map[[2]string]*pageMemory{},
		book: o.Book, addrs: o.Addrs, after: o.After, waiting: map[[2]string]chan struct{}{},
		asked: map[[2]string]time.Time{}, nextHold: map[[2]string][]chan struct{}{}, known: map[[2]string]peerHas{}, closed: make(chan struct{}),
		budget: newPullBudget(PullBudgetRate, PullBudgetBurst), lastEx: map[[2]string]time.Time{}, strangerBy: map[string]*tokens{}}
	r.reached = x.exchangedIn
	if x.after == nil {
		x.after = time.After
	}
	if x.addrs == nil {
		x.addrs = func() []string { return nil }
	}
	if x.pageLimit <= 0 || x.pageLimit > wire.MaxPageRecords {
		x.pageLimit = wire.MaxPageRecords
	}
	if x.offerLimit <= 0 || x.offerLimit > wire.MaxOfferRecords {
		x.offerLimit = wire.MaxOfferRecords
	}
	return x
}
