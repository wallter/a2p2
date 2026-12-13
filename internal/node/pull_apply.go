package node

// Applying a pull response: placing its records and log entries, storing its observations, and checking its shape.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// ---- placing records ----

// placed counts what placing a page or an offer did; blocked are the
// streams of records that could not be stored (refused, or behind one
// that was).
type placed struct {
	stored, repaired int
	blocked          map[streamKey]bool
}

// place checks and places each received record wire (PROTOCOL
// section 2) inside tx under membership st, counting the refused in *refused.
// keys are those of the log as staged in tx, so a record whose author's
// grant arrived in the same exchange verifies.
func (r *Rooms) place(tx *store.Tx, rl *roomLog, st members.State, look func(string) *core.VerifiedEntry,
	keys core.Keys, wires []json.RawMessage, refused *int, now time.Time) (placed, error) {
	p := placed{blocked: map[streamKey]bool{}}
	for _, w := range wires {
		rec, err := core.ParseRecord(w)
		if err != nil {
			*refused++
			continue
		}
		a := rec.Author()
		k := streamKey{a, rec.Fields().Epoch}
		if rec.Fields().Room != rl.id {
			*refused++
			continue
		}
		if a != r.m.ID && !slices.Contains(st.Admitted, a) {
			*refused++
			continue
		}
		v, err := rec.Verified(keys)
		if err != nil {
			*refused++
			p.blocked[k] = true
			continue
		}
		out, err := tx.PutRecordPlanned(v, 0, r.recordPlan(st, look, v, now))
		if err != nil {
			return p, err
		}
		switch out {
		case store.OutcomeStored:
			p.stored++
		case store.OutcomeRepaired:
			p.repaired++
		case store.OutcomeHeld:
		default: // fork, future, not_next, link_missing
			*refused++
			p.blocked[k] = true
		}
	}
	return p, nil
}

func refusalCodeOr(err error, def string) string {
	if c := core.RefusalCode(err); c != "" {
		return c
	}
	return def
}

// ---- observations ----

// observation builds the rows recording what a peer reported: for each
// author it takes, its digest and detail. asked are the authors whose
// digests it was asked for; one of them without a digest holds nothing. A
// detail is known when the peer sent it (and it matches the digest), when
// the digest equals this machine's own (so the summaries are equal), or
// when the digest is the one stored before with its detail; otherwise it
// is unknown until sent (PROTOCOL 4.3, item 4).
func observation(takes, asked []string, digests map[string]string, detail map[string][]store.StreamDetail,
	own summary, old map[string]store.Observation) []store.Observation {
	var out []store.Observation
	for _, a := range takes {
		o := store.Observation{Author: a}
		d, held := digests[a]
		sent, hasSent := detail[a]
		switch {
		case !held && !slices.Contains(asked, a):
			// It takes the author, but its digest was not asked for.
		case !held && len(sent) == 0:
			o.Detail = []store.StreamDetail{}
		case !held:
			// A detail without a digest: not believed.
		case hasSent && len(sent) > 0 && digestOf(sent) == d:
			o.Digest, o.Detail = d, sent
		case own.digests[a] == d:
			o.Digest, o.Detail = d, own.detail[a]
		case old[a].Digest == d && old[a].Detail != nil:
			o.Digest, o.Detail = d, old[a].Detail
		default:
			o.Digest = d
		}
		out = append(out, o)
	}
	return out
}

// detailRows are the rows a sent detail says: per author, what it holds
// ([] and no digest when nothing).
func detailRows(detail map[string][]store.StreamDetail) []store.Observation {
	var out []store.Observation
	for _, a := range sortedIDs(detail) {
		o := store.Observation{Author: a, Detail: detail[a]}
		if len(o.Detail) > 0 {
			o.Digest = digestOf(o.Detail)
		} else {
			o.Detail = []store.StreamDetail{}
		}
		out = append(out, o)
	}
	return out
}

func observedMap(obs []store.Observation) (map[string]store.Observation, *store.PeerLog) {
	m := map[string]store.Observation{}
	var log *store.PeerLog
	for _, o := range obs {
		if o.Author == "" {
			log = o.Log
			continue
		}
		m[o.Author] = o
	}
	return m, log
}

// next returns the count of a new observation.
func (x *Exchange) next() int64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.made++
	return x.made
}

// later reports whether an observation counted n is later than the one
// stored for room and peer.
func (x *Exchange) later(room, peer string, n int64) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return n > x.latest[[2]string{room, peer}]
}

// stored records that the observation counted n is stored. r.mu is held
// from later to stored, so no other observation is stored between.
func (x *Exchange) stored(room, peer string, n int64) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if k := [2]string{room, peer}; n > x.latest[k] {
		x.latest[k] = n
	}
}

// observe writes the rows, an observation dated at, and notes the known
// position of every stream a known detail reports for an author admitted
// here, as the model's observe does: a hint, which the same peer's later
// report lowers. whole replaces what was observed of
// the peer; otherwise only the rows given (and the log) are.
func observe(tx *store.Tx, room, peer string, st members.State, rows []store.Observation, log store.PeerLog, at time.Time,
	whole bool) error {
	all := append(slices.Clone(rows), store.Observation{Author: "", Log: &log})
	write := tx.ObservePart
	if whole {
		write = tx.Observe
	}
	if err := write(room, peer, at, all); err != nil {
		return err
	}
	for _, o := range rows {
		if !slices.Contains(st.Admitted, o.Author) || o.Detail == nil {
			continue
		}
		known := map[string]int64{}
		for _, s := range o.Detail {
			known[s.E] = s.C
		}
		if err := tx.NoteKnown(room, peer, o.Author, known, at); err != nil {
			return err
		}
	}
	return nil
}

// CodeBadResponse counts a response refused because its shape did not fit
// its request (PROTOCOL 4.2).
const CodeBadResponse = "bad_response"

// checkResponse checks a response against its request before anything of
// it is applied: its form for the request's form; to an opening, same
// with no entries, or authors and digests whose sum is the one sent; to a
// continuing request, the detail of the first authors asked, in order,
// and page records only by them; the limits and the whole size
// (PROTOCOL 4.2, 4.3 step 5).
func checkResponse(resp *PullResponse, q *PullRequest) error {
	bad := func(what string) error { return fmt.Errorf("pull: bad response: %s", what) }
	if resp == nil || resp.V != PullVersion {
		return bad("v")
	}
	switch {
	case len(resp.Log.Entries) > MaxLogEntries || len(resp.Log.Heads) > MaxLogHeads || len(resp.Log.Extra) > MaxLogExtra ||
		!uniqueIDs(resp.Log.Heads) || !uniqueIDs(resp.Log.Extra):
		return bad("log")
	case len(resp.Page) > MaxPageRecords:
		return bad("page")
	case len(resp.Log.Heads) == 0:
		return bad("log heads")
	case len(resp.Peers) > MaxPeersListed, resp.Peers != nil && !q.Peers:
		return bad("peers")
	case !checkWants(resp.Want):
		return bad("want")
	}
	for _, p := range resp.Peers {
		if !validPeer(p) {
			return bad("peer")
		}
	}
	if q.Sum != "" {
		switch {
		case resp.Detail != nil || resp.Page != nil || resp.More:
			return bad("page or detail to an opening")
		case resp.Same && (resp.Authors != nil || resp.Digests != nil || resp.Sum != "" ||
			len(resp.Log.Entries) > 0 || resp.Log.More):
			return bad("same with more than the log heads")
		case resp.Same:
			return checkSize(resp, bad)
		case len(resp.Authors) < 1 || len(resp.Authors) > MaxPullAuthors || !uniqueNodes(resp.Authors):
			return bad("authors")
		}
		for a, d := range resp.Digests {
			if !slices.Contains(resp.Authors, a) || len(d) != core.HashHexLen || !isLowerHex(d) {
				return bad("digests")
			}
		}
		if resp.Sum != sumOf(resp.Digests) {
			return bad("sum")
		}
		return checkSize(resp, bad)
	}
	if resp.Same || resp.Authors != nil || resp.Digests != nil || resp.Sum != "" {
		return bad("detail form")
	}
	// The detail of the first authors asked, in order: the rest left out.
	asked, got := sortedIDs(q.Detail), sortedIDs(resp.Detail)
	if len(got) > len(asked) || !slices.Equal(got, asked[:len(got)]) {
		return bad("detail")
	}
	for _, d := range resp.Detail {
		if d == nil || checkDetail(d) != nil {
			return bad("detail")
		}
	}
	for _, w := range resp.Page {
		if rec, err := core.ParseRecord(w); err == nil {
			if _, ok := resp.Detail[rec.Author()]; !ok {
				return bad("page record of an author not in the detail")
			}
		}
	}
	return checkSize(resp, bad)
}

func checkSize(resp *PullResponse, bad func(string) error) error {
	if jsonSize(resp) > maxResponseBytes {
		return bad("size")
	}
	return nil
}

// appliedResp is what applying one response did.
type appliedResp struct {
	entries          bool
	stored, repaired int
	blocked          map[streamKey]bool
	refused          int  // records and entries of it refused
	gone             bool // the peer is not a member here: its page was not taken
	observed         bool // what the peer said it holds was stored
}

// errPeerGone: the answering peer is not a member here and its answer's
// entries do not make it one (Exchange.apply); nothing of it is stored.
var errPeerGone = errors.New("pull: the answering peer is not a member here")

// apply applies one response to the request p in one transaction: its log
// entries, then, if the peer is still a member here, its page and what the
// peer said it holds, dated when p was built (PROTOCOL 4.4): equal to
// this machine's summary on same (not after a same to seen, which says
// only that nothing changed), its digests, or the detail it sent.
func (x *Exchange) apply(ctx context.Context, room, peer string, gen int64, p prepared, resp *PullResponse) (appliedResp, error) {
	r := x.r
	r.mu.Lock()
	defer r.mu.Unlock()
	rl := r.rooms[room]
	if rl == nil || rl.gen != gen {
		return appliedResp{}, ErrStaleGeneration
	}
	now := r.m.now()
	var a appliedResp
	refused := 0
	// T4, as Exchange.serve and Rooms.receiveJoin: a peer's log entries
	// count only if it is a member here before them or they make it one.
	// One removed while its answer was on the way gets nothing stored: the
	// batch is refused and the room's state rolls back.
	wasMember := slices.Contains(rl.st.Members, peer)
	commit := func(ctx context.Context, b *store.LogBatch, st members.State, look func(string) *core.VerifiedEntry, keys core.Keys) (int64, error) {
		if !wasMember && !slices.Contains(st.Members, peer) {
			return 0, errPeerGone
		}
		a = appliedResp{entries: b != nil}
		var n int64
		_, err := r.m.st.Exchange(ctx, room, gen, func(tx *store.Tx) error {
			if b != nil {
				var err error
				if n, err = tx.ApplyLog(*b); err != nil {
					return err
				}
			}
			if !slices.Contains(st.Members, peer) {
				a.gone = true
				return nil
			}
			pl, err := r.place(tx, rl, st, look, keys, resp.Page, &refused, now)
			if err != nil {
				return err
			}
			a.stored, a.repaired, a.blocked = pl.stored, pl.repaired, pl.blocked
			plog := store.PeerLog{Heads: resp.Log.Heads, Extra: resp.Log.Extra}
			a.observed = x.later(room, peer, p.order)
			switch {
			case !a.observed:
				// A later observation is stored: this older one is not.
			case resp.Same && (p.req.Seen == "" || p.req.Seen == p.req.Sum):
				err = observe(tx, room, peer, st, p.own.rows(), plog, p.at, true)
			case resp.Same:
				err = tx.ObserveLog(room, peer, p.at, plog)
			case p.req.Sum != "":
				var old []store.Observation
				if old, err = tx.Reader().Observed(room, peer); err == nil {
					om, _ := observedMap(old)
					rows := observation(resp.Authors, resp.Authors, resp.Digests, nil, p.own, om)
					err = observe(tx, room, peer, st, rows, plog, p.at, true)
				}
			default:
				err = observe(tx, room, peer, st, detailRows(resp.Detail), plog, p.at, false)
			}
			if err != nil {
				return err
			}
			a.refused += refused
			return nil
		})
		if err == nil && a.observed {
			x.stored(room, peer, p.order)
		}
		return n, err
	}
	res, err := r.ingestWith(ctx, rl, gen, rawBytes(resp.Log.Entries), nil, commit)
	if errors.Is(err, errPeerGone) {
		return appliedResp{gone: true}, nil
	}
	if err != nil {
		return appliedResp{}, err
	}
	for _, x := range res {
		if x.Disposition == members.Invalid {
			a.refused++
		}
	}
	return a, nil
}
