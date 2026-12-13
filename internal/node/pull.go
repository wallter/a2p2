package node

// The pull exchange between machines (DESIGN section 4, PROTOCOL
// section 4; rules [R3], [R4], [R5], [RM1] to [RM3] of
// internal/model/delivery): the one request type that moves records and
// log entries, carried both ways. This file holds the Exchange and what
// every part of it uses; the phases are in the pull_*.go files, named for
// them. Both work over Rooms and a PullTransport (internal/peer carries
// it over HTTP/2); waiting pulls are in waiting.go, the scheduler in
// sched.go.

import (
	"context"
	"slices"
	"sync"
	"time"
)

// PullTransport sends one pull request for a room to a peer, identified by
// its node id, and returns its response. A refused request is a
// *PullError. The transport authenticates the peer (pinned TLS, step 5b);
// the server learns the requester's node id from it, never from the body.
type PullTransport interface {
	Pull(ctx context.Context, peer string, req *PullRequest) (*PullResponse, error)
}

// ErrPeerNotMember: the peer is not a member of the room in this machine's
// view, so nothing is pulled from it, or what it sent is not taken [RM1].
var ErrPeerNotMember = &UserError{"the peer is not a member of the room here", ErrorNotAllowed}

// ExchangeOpts bounds what one request or response carries.
type ExchangeOpts struct {
	PageLimit  int // records per page; 0: MaxPageRecords
	OfferLimit int // records per offer; 0: MaxOfferRecords
	// Book is where peers' addresses are learned (addrs in requests,
	// peers in responses) and listed from; nil: none are.
	Book *AddrBook
	// Addrs are this machine's own addresses, sent in opening requests.
	Addrs []string
	// Links are this machine's own link URLs (link_advertise, while
	// networking is on), sent in addrs beside Addrs, at most
	// core.TokenMaxLinks and MaxAddrs in all.
	Links []string
	// After is the timer of a held response; nil: time.After.
	After func(time.Duration) <-chan time.Time
}

// Exchange is the pull exchange of one machine.
type Exchange struct {
	r          *Rooms
	t          PullTransport
	pageLimit  int
	offerLimit int
	book       *AddrBook
	addrs      []string
	links      []string
	after      func(time.Duration) <-chan time.Time
	files      *Files      // set by UseFiles: wants in answers, files after pulls
	budget     *pullBudget // the requester's tokens per peer (budget.go)

	// In memory, per room and peer (PROTOCOL 4.5): refused, how the
	// peer last refused this machine as not a member; heard, the log heads
	// of the last request from it; seen, the peer's sum after the last
	// round with it that stored nothing, and this machine's then.
	mu      sync.Mutex
	refused map[[2]string]*refusal
	heard   map[[2]string][]string
	seen    map[[2]string]seenSums
	// resume is, per room and peer, the author whose detail an exchange
	// that ended Capped was taking: the next one starts there (round);
	// carries, what it and those before it in the run had sent (Pull).
	resume  map[[2]string]string
	carries map[[2]string]carried
	// As a server, per room and peer: evidence, the held and refused log
	// entries sent that the peer cannot list in its extra (sent once until
	// its log heads change); pages, the streams of the last page and those
	// found blocked at the peer in its continuation (until its next
	// opening request).
	evidence map[[2]string]map[string]bool
	pages    map[[2]string]*pageMemory
	// made counts observations as they are made: a request built, or one
	// received. latest is, per room and peer, the count of the observation
	// stored last; a response to a request built before it is not stored
	// over it [R5]. In memory: no request outlives the process.
	made   int64
	latest map[[2]string]int64
	// waiting is, per room and peer, the held response now waiting; a new
	// one closes its channel, which releases it (waiting.go).
	waiting map[[2]string]chan struct{}
	// asked is, per room and peer, when its peers were last asked for.
	asked map[[2]string]time.Time
	// lastEx is, per room and peer, when an exchange with it last ended
	// without an error (pullstate.go); strangers, the budget of requests
	// with log entries from keys that are not members.
	lastEx    map[[2]string]time.Time
	strangers tokens
	// strangerBy is that budget's share per source group, strangerBusy
	// how many such requests are being served (strangerEntries).
	strangerBy   map[string]*tokens
	strangerBusy int
	// nextHold is, per room and peer, the channels to close at the next
	// hold registered (NextHold); closed, by Close: no more holds.
	nextHold map[[2]string][]chan struct{}
	closed   chan struct{}
	closing  sync.Once

	// Test hooks. atRelease runs where a held response is released (step
	// 10 of PROTOCOL 4.4; step 5b holds there); withhold makes a
	// server leave a record out of what it sends, as a faulty member would.
	atRelease func(room, peer string, q *PullRequest)
	withhold  func(id string) bool
}

// NewExchange returns the exchange of the machine behind r over t.
func NewExchange(r *Rooms, t PullTransport, o ExchangeOpts) *Exchange {
	x := &Exchange{r: r, t: t, pageLimit: o.PageLimit, offerLimit: o.OfferLimit, refused: map[[2]string]*refusal{},
		heard: map[[2]string][]string{}, seen: map[[2]string]seenSums{}, resume: map[[2]string]string{}, carries: map[[2]string]carried{}, latest: map[[2]string]int64{},
		evidence: map[[2]string]map[string]bool{}, pages: map[[2]string]*pageMemory{},
		book: o.Book, addrs: slices.Clone(o.Addrs), links: ownLinks(o.Links), after: o.After, waiting: map[[2]string]chan struct{}{},
		asked: map[[2]string]time.Time{}, nextHold: map[[2]string][]chan struct{}{}, closed: make(chan struct{}),
		budget: newPullBudget(PullBudgetRate, PullBudgetBurst), lastEx: map[[2]string]time.Time{}, strangerBy: map[string]*tokens{}}
	r.reached = x.exchangedIn
	if x.after == nil {
		x.after = time.After
	}
	if len(x.addrs) > MaxAddrs {
		x.addrs = x.addrs[:MaxAddrs]
	}
	if x.pageLimit <= 0 || x.pageLimit > MaxPageRecords {
		x.pageLimit = MaxPageRecords
	}
	if x.offerLimit <= 0 || x.offerLimit > MaxOfferRecords {
		x.offerLimit = MaxOfferRecords
	}
	return x
}
