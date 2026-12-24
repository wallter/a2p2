package node

import (
	"context"
	"reflect"

	"github.com/wallter/a2p2/internal/store"
)

// A push is the answer that ends a waiting pull with the new records themselves, so that a message needs one leg and
// not three. It is only a short cut: what it misses, or the requester refuses, leaves the two sums different, and the
// ordinary round that follows brings it.

// PushMemoryBytes bounds what one machine keeps, over all rooms, to know what to push. Peers of a room that need nothing
// share one summary, about 0.2 MB in a room of 64 machines after 30 days of daily restarts. Above the bound the summary
// not used for longest goes first, and its peers get an ordinary round instead of a push.
const PushMemoryBytes int = 8 << 20

// peerHas is what a peer whose sum is sum needs nothing of: what this machine held when the peer said so.
type peerHas struct {
	sum  string
	held *heldSummary
}

// heldSummary is shared by the peers of a room that need nothing of the same state. Exchange.mu guards it.
type heldSummary struct {
	summary
	own   string
	bytes int
	used  int64
}

func (x *Exchange) knownHave(room, peer, sum string) (summary, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	k, ok := x.known[[2]string{room, peer}]
	if !ok || k.sum != sum {
		return summary{}, false
	}
	return k.held.summary, true
}

// remember must be called under the rooms lock under which have was read: an overlapping request of the same peer
// would otherwise put an older state back, and what was pushed since would go out again.
func (x *Exchange) remember(room, peer, sum string, have summary) {
	own := have.sum()
	x.mu.Lock()
	defer x.mu.Unlock()
	x.made++
	key := [2]string{room, peer}
	held := x.known[key].held
	if held == nil || held.own != own {
		held = &heldSummary{own: own}
		for k, h := range x.known {
			if k[0] == room && h.held.own == own {
				held = h.held
				break
			}
		}
	}
	fresh := held.used == 0
	held.summary, held.used = have, x.made
	x.known[key] = peerHas{sum, held}
	if fresh {
		held.bytes = have.memory()
		x.trimPushMemory(PushMemoryBytes)
	}
}

// trimPushMemory is called with Exchange.mu held.
func (x *Exchange) trimPushMemory(limit int) {
	for {
		total := 0
		var oldest *heldSummary
		counted := map[*heldSummary]bool{}
		for _, k := range x.known {
			if counted[k.held] {
				continue
			}
			counted[k.held] = true
			total += k.held.bytes
			if oldest == nil || k.held.used < oldest.used {
				oldest = k.held
			}
		}
		if oldest == nil || total <= limit {
			return
		}
		pruneKeys(x.known, func(k [2]string) bool { return x.known[k].held != oldest })
	}
}

var (
	streamBytes = int(reflect.TypeFor[store.StreamDetail]().Size())
	numberBytes = int(reflect.TypeFor[int64]().Size())
	stringBytes = int(reflect.TypeFor[string]().Size())
)

// memory is about what s takes in memory; the overhead of its maps is left out.
func (s summary) memory() int {
	n := 0
	for _, a := range s.authors {
		n += stringBytes + len(a)
	}
	for a, ds := range s.detail {
		n += len(a) + len(s.digests[a])
		for _, d := range ds {
			n += streamBytes + len(d.E) + numberBytes*(cap(d.NB)+cap(d.W))
		}
	}
	return n
}

// push replaces the digests in b by the records that came since the peer was known to need nothing. It leaves b alone
// if the peer's sum is another one by now, or nothing came that the peer may have. Whatever it pushes counts as known
// from then on, so a record that the peer refuses is pushed once.
func (x *Exchange) push(ctx context.Context, rl *roomLog, peer, theirSum string, b *built) error {
	have, ok := x.knownHave(rl.id, peer, theirSum)
	if !ok {
		return nil
	}
	return x.r.m.view(ctx, rl.id, func(v *roomView) error {
		// The sum must speak about the view of the page: a message can be written since b was built.
		own, err := x.r.summarize(v, rl.st)
		if err != nil {
			return err
		}
		var authors []string
		for a, d := range own.digests {
			if have.digests[a] != d {
				authors = append(authors, a)
			}
		}
		resp := &PullResponse{V: PullVersion, Sum: own.sum(), Log: b.resp.Log}
		items, _, err := x.buildPage(v, readableBy(v, rl.st.Permissions[peer]), have.detail, authors, nil, nil,
			x.pageLimit, x.maxResponseBytes-jsonSize(resp)-wireMargin)
		if err != nil || len(items) == 0 {
			return err
		}
		b.resp, b.items = resp, items
		x.remember(rl.id, peer, resp.Sum, own)
		return nil
	})
}

// pushed says that an answer to an opening is a push. An answer to a continuing request has no sum.
func (r *PullResponse) pushed() bool { return r.Sum != "" && len(r.Page) > 0 && r.Authors == nil }

func (r *PullResponse) goodPush() bool {
	return hash(r.Sum) && !r.Same && !r.More && r.Digests == nil && r.Detail == nil &&
		len(r.Log.Entries) == 0 && !r.Log.More
}
