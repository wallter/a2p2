package node

// The requester's side: Pull runs one whole exchange of rounds with a peer for a room.

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// ---- the requester ----

// PullOpts are the requester's choices for one exchange.
type PullOpts struct {
	// The scheduler can ask for heads before sending a log to a peer
	// it has never observed. One-shot callers send entries immediately.
	headsFirst bool
	// Offer attaches, to each request, records the peer lacks by its last
	// observed summary [RM3]; none without one.
	Offer bool
	// OfferLimit, if above 0 and below the exchange's, bounds the records
	// of one offer (the scheduler halves it after a 413).
	OfferLimit int
	// WaitMS, above 0, makes the exchange's first request a waiting pull
	// (PROTOCOL 4.4 step 9) if it gives the peer nothing (no records, no
	// log entries): the server holds a same answer up to it. A request
	// that gives something never waits, so its answer comes at once.
	WaitMS int64
	// Stop, closed while that first request waits for its token or its
	// answer, abandons it: Pull returns ErrWaitStopped (a local change
	// re-issues it with an offer). A request that gives something is
	// never abandoned for it.
	Stop <-chan struct{}
}

// ErrWaitStopped: Pull's waiting request was abandoned because Stop closed.
var ErrWaitStopped = errors.New("pull: waiting request stopped")

// PullStats says what one exchange did.
type PullStats struct {
	Requests  int // requests sent
	Responses int // responses applied
	Rounds    int
	Stored    int  // records stored from pages
	Repaired  int  // texts repaired from pages
	Entries   int  // responses whose log entries changed the room log
	Offered   int  // records offered
	Given     int  // log entries given
	Same      int  // rounds answered same
	SeenSame  int  // of them, to a request that carried seen
	Closed    bool // the exchange ended with a same to a request without seen
	Stalled   int  // continuations ended because they did not advance
	TooLarge  int  // authors whose detail alone did not fit in a request
	Capped    bool // ended at pullRoundsPerPull rounds or pullMaxRequests requests

	// heads are the log heads the peer advertised in its last response.
	heads []string
	// relog: the peer's last answer removed it here and its log has more
	// (round): the next request only reads the rest of the log.
	relog bool
	// resume is the first author of the detail being taken (round).
	resume string
}

// refusal is how a peer last refused this machine as not a member: full,
// the next opening request sends the whole accepted log (once); muted, it
// was refused that too, and openings carry no entries until this
// machine's log heads (own) or those heard from the peer change, or until
// (F22): then it is asked again as after a first refusal. mutes counts the
// mutes of this run of refusals, which sets how long the next one lasts
// (muteFor).
type refusal struct {
	full, muted bool
	own, heard  []string
	since       time.Time // the first not_member of this run of refusals
	until       time.Time
	mutes       int
}

// How long a peer that refused this machine twice running is left alone
// before it is asked again with the whole log: 5 minutes, doubling at each
// mute of the same run of refusals, to an hour (F22). A machine that
// reaches a room only through that peer, as a laptop behind a listener
// does, would otherwise never ask again until its daemon restarted, when
// the listener left and joined again or was restored.
const (
	muteMin = 5 * time.Minute
	muteMax = time.Hour
)

func muteFor(mutes int) time.Duration {
	d := muteMin
	for i := 1; i < mutes && d < muteMax; i++ {
		d *= 2
	}
	return min(d, muteMax)
}

// seenSums is a peer's sum, and this machine's, after a round with it
// that stored nothing on either side and refused, skipped or cut nothing;
// for the room's generation gen, from at, for at most seenFor.
type seenSums struct {
	server, own string
	gen         int64
	at          time.Time
}

// seenFor bounds how long seen is kept: a safety net against a change
// that moves neither hash.
const seenFor = time.Hour

// Pull runs one exchange with peer for room: rounds of an opening request
// with this machine's sum (and seen, an offer and the log entries the peer
// lacks), answered same or with the peer's digests; then continuing
// requests carrying this machine's detail for the authors whose digests
// differ, 16 at a time within the request limit, each answered with a
// page, repeated while something was cut and the continuation advances. A
// round that stored nothing on either side ends the exchange, and the
// peer's sum is remembered as seen (PROTOCOL 4.3). Each response is
// applied in one transaction, only if the room's generation is unchanged:
// its log entries, then its page under the gap-free rule [R4] if the peer
// is still a member here [RM1], then what the peer said it holds [R5]. A
// refusal is returned as it is: the scheduler decides when to try again.
func (x *Exchange) Pull(ctx context.Context, room, peer string, o PullOpts) (PullStats, error) {
	var st PullStats
	gen, err := x.r.Gen(room)
	if err != nil {
		return st, err
	}
	// run.sent is the records and log entries given to the peer in this
	// exchange, and in the run of exchanges cut by the cap before it, so
	// st.Offered counts only records not offered before in that run.
	// A false value allows one retry after a restore. Keep the key so
	// another attempt cannot count as fresh work for the scheduler.
	run := x.carried(room, peer, gen)
	defer func() { x.carry(room, peer, run, st.Capped) }()
	if x.files != nil {
		// what the exchange stored may end files here [F1], and the
		// manifests of headers it brought are fetched now (PROTOCOL 10.2)
		defer func() {
			x.files.sweepRoom(context.WithoutCancel(ctx), room)
			if st.Stored > 0 {
				x.files.Soon(room)
			}
		}()
	}
	for st.Rounds < pullRoundsPerPull {
		st.Rounds++
		progress, err := x.round(ctx, room, peer, gen, o, &st, &run)
		if errors.Is(err, errPullCapped) {
			// What was applied is kept; the next exchange goes on, its
			// detail from where this one stopped. A cut exchange that left
			// every head the peer named accepted here still counts for
			// maySign: the cut was in the messages, not the log.
			st.Capped = true
			x.setResume(room, peer, st.resume)
			x.pulled(room, peer, gen, st.heads)
			return st, nil
		}
		if err != nil {
			return st, err
		}
		if !progress {
			x.pulled(room, peer, gen, st.heads)
			return st, nil
		}
	}
	// Only a peer changing all the time gets here: counted, not an error.
	st.Capped = true
	x.pulled(room, peer, gen, st.heads)
	return st, nil
}

// pulled marks the room caught up (maySign) after an exchange with peer,
// a current member, in which every log head it advertised last is
// accepted here: a peer that names newer heads and does not hand them
// over, or hands over entries that are not accepted, unlocks nothing.
func (x *Exchange) pulled(room, peer string, gen int64, heads []string) {
	x.exchanged(room, peer) // noted for OnlyReached
	x.r.caughtUp(room, peer, gen, heads)
}

// caughtUp marks room caught up with peer's log if peer is a current
// member and every one of heads (what it advertised) is accepted here.
// The puller calls it at the end of an exchange with the heads of the
// peer's last response (Exchange.pulled); the server, with the heads of a
// request it has just applied (Exchange.serve). It is the one place the
// rule is written.
func (r *Rooms) caughtUp(room, peer string, gen int64, heads []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.caughtUpLocked(room, peer, gen, heads)
}

// caughtUpLocked is caughtUp with r.mu held.
func (r *Rooms) caughtUpLocked(room, peer string, gen int64, heads []string) {
	rl := r.rooms[room]
	// A full list may have been cut at MaxLogHeads (logHeads), leaving
	// out a head not held here: it unlocks nothing.
	if rl == nil || gen != 0 && rl.gen != gen || len(heads) == 0 || len(heads) >= MaxLogHeads ||
		!slices.Contains(rl.st.Members, peer) {
		return
	}
	for _, h := range heads {
		if rl.state[h].State != store.LogAccepted {
			return
		}
	}
	rl.pulled = true
}

// errPullCapped: the exchange has sent pullMaxRequests (Pull).
var errPullCapped = errors.New("pull: request cap of the exchange reached")
