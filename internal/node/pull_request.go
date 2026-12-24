package node

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

const pullRoundsPerPull = 32

// The limits a test lowers to reach them.
var (
	maxRequestBytes = wire.MaxRequestBytes
	maxLogExtra     = wire.MaxLogExtra
)

type PullOpts struct {
	headsFirst bool

	Offer bool

	OfferLimit int

	WaitMS int64

	Stop <-chan struct{}
}

var ErrWaitStopped = errors.New("pull: waiting request stopped")

type PullStats struct {
	Requests  int
	Responses int
	Rounds    int
	Stored    int
	Repaired  int
	Entries   int
	Offered   int
	Given     int
	Same      int
	SeenSame  int
	Closed    bool
	Stalled   int
	TooLarge  int
	Capped    bool

	heads []string

	relog bool

	resume string

	wants []wire.PullWant // of the last answer that had any
}

type refusal struct {
	full, muted bool
	own, heard  []string
	since       time.Time
	until       time.Time
	mutes       int
}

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

type seenSums struct {
	server, own string
	gen         int64
	at          time.Time
}

const seenFor = time.Hour

func (x *Exchange) Pull(ctx context.Context, room, peer string, o PullOpts) (PullStats, error) {
	var st PullStats
	gen, err := x.r.Gen(room)
	if err != nil {
		return st, err
	}

	run := x.carried(room, peer, gen)
	defer func() { x.carry(room, peer, run, st.Capped) }()
	defer func() {
		if st.Stored+st.Repaired+st.Entries > 0 {
			x.r.m.wakeSecrets(room)
		}
	}()
	if x.files != nil {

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

	st.Capped = true
	x.pulled(room, peer, gen, st.heads)
	return st, nil
}

func (x *Exchange) pulled(room, peer string, gen int64, heads []string) {
	x.exchanged(room, peer)
	x.r.caughtUp(room, peer, gen, heads)
}

func (r *Rooms) caughtUp(room, peer string, gen int64, heads []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.caughtUpLocked(room, peer, gen, heads)
}

func (r *Rooms) caughtUpLocked(room, peer string, gen int64, heads []string) {
	rl := r.rooms[room]

	if rl == nil || gen != 0 && rl.gen != gen || len(heads) == 0 || len(heads) >= wire.MaxLogHeads ||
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

var errPullCapped = errors.New("pull: request cap of the exchange reached")
