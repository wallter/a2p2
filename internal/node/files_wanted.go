package node

import (
	"context"
	"maps"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

// wantCount says how often a want counted as work, and when it last did.
type wantCount struct {
	n  int
	at time.Time
}

// wantAgain is WantRepeat with room for a repeat that travels faster than the
// want before it: the peer spaces them when it sends, this machine sees them
// arrive.
const wantAgain = core.WantRepeat / 2

// newWork reports whether ws, the wants of a pull answer, hold one that this
// machine can upload for and that an honest peer would send now. The scheduler
// asks only about an answer it would else call a spin, so the back-off bounds
// the checks too. An honest peer sends a want at most WantTries times,
// WantRepeat apart, so more than that counts for nothing, and neither does a
// want for what this machine does not serve. A peer that sends wants for ever
// thus gets WantTries early answers a file, and then the back-off.
func (f *Files) newWork(ctx context.Context, room, peer string, ws []wire.PullWant) bool {
	if len(ws) == 0 {
		return false
	}
	now := f.m.now()
	f.mu.Lock()
	maps.DeleteFunc(f.wanted, func(_ [5]string, c wantCount) bool { return elapsed(c.at, now, core.WantLife) })
	f.mu.Unlock()
	work := false
	for _, w := range ws {
		k := upKey(peer, room, w)
		if !f.mayCount(k, now) {
			continue
		}
		if c, err := f.check(ctx, room, w.M, w.H, peer); err != nil || !c.uploads(w.V) {
			continue
		}
		f.mu.Lock()
		f.wanted[k] = wantCount{f.wanted[k].n + 1, now}
		f.mu.Unlock()
		work = true
	}
	return work
}

func (f *Files) mayCount(k [5]string, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.wanted[k]
	return !ok || c.n < core.WantTries && elapsed(c.at, now, wantAgain)
}

// uploads says whether this machine answers a want for version v with bytes.
func (c fileCheck) uploads(v string) bool {
	return c.servable() && c.selfAuth && c.mf.Winner.ID == v
}
