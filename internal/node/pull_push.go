package node

import "context"

// A push is the answer that ends a waiting pull with the new records themselves, so that a message needs one leg and
// not three. It is only a short cut: what it misses, or the requester refuses, leaves the two sums different, and the
// ordinary round that follows brings it.

// peerHas is what a peer whose sum is sum needs nothing of: what this machine held when the peer said so.
type peerHas struct {
	sum  string
	have summary
}

func (x *Exchange) knownHave(room, peer, sum string) (summary, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	k, ok := x.known[[2]string{room, peer}]
	return k.have, ok && k.sum == sum
}

func (x *Exchange) remember(room, peer, sum string, have summary) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.known[[2]string{room, peer}] = peerHas{sum, have}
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
