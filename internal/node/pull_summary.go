package node

// The summary of what this machine holds (PROTOCOL 4.3): per author its detail and digest, and the sum of them.

import (
	"context"
	"slices"

	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// ---- summaries ----

// summary is one machine's two-level summary of a room: the authors it
// takes (its Admitted set [R3]), the detail of each it holds anything of,
// and their digests.
type summary struct {
	authors []string
	detail  map[string][]store.StreamDetail
	digests map[string]string
}

// summarize builds this machine's summary of v's room under membership st.
// A missing text is wanted only if this machine's permission lets it hold
// it now: undecided text (a frontier head not held) is not asked for, so
// no page slot goes on text that would not be taken. v is loaded only if
// some text is missing (roomView.ensure): the summary itself comes from
// the store's (Reader.Summary).
func (r *Rooms) summarize(v *roomView, st members.State) (summary, error) {
	s := summary{authors: slices.Sorted(slices.Values(st.Admitted)), detail: map[string][]store.StreamDetail{},
		digests: map[string]string{}}
	rows, err := v.rd.Summary(v.room, v.now)
	if err != nil {
		return s, err
	}
	perm, member := st.Permissions[r.m.ID]
	for _, row := range rows {
		if _, ok := slices.BinarySearch(s.authors, row.Author); !ok {
			continue
		}
		if row.PastRetention {
			// Live text counted expired by the clock: ask for the pruning
			// pass that marks it so durably, as reading it would (keep).
			r.m.pruneDue.Store(true)
		}
		var wanted []int64
		for i, n := range row.Missing {
			if !member && row.Author != r.m.ID {
				break
			}
			// Defensive, and no test needs it: v.get reads the record
			// itself, and what loading the view adds here is the room's
			// member list (v.hidden), which cannot hide an author of rows
			// already filtered by st.Admitted, and the streams' first
			// records, which textAccess loads for itself. Kept so that a
			// later use of v below does not meet an unloaded view.
			if err := v.ensure(); err != nil {
				return s, err
			}
			x, err := v.get(row.MissingIDs[i])
			if err != nil {
				return s, err
			}
			if x == nil {
				continue
			}
			acc := store.TextReadable
			if row.Author != r.m.ID {
				if acc, err = textAccess(v, perm, x.author, x.f, x.id); err != nil {
					return s, err
				}
			}
			if acc == store.TextReadable {
				wanted = append(wanted, n)
			}
		}
		s.detail[row.Author] = append(s.detail[row.Author], streamDetail(row.Epoch, row.Contig, row.Floor, row.NoBody, wanted))
	}
	for a, d := range s.detail {
		s.digests[a] = digestOf(d)
	}
	return s, nil
}

// viewLazy is Machine.view with the room's streams read only when fn
// first needs them (ensure): what a summary that holds no missing text
// never does (summarize).
func (m *Machine) viewLazy(ctx context.Context, room string, fn func(*roomView) error) error {
	now := m.now()
	return m.st.View(ctx, func(rd *store.Reader) error {
		v := m.newView(rd, room, now)
		defer func() {
			if v.expiry.clockOnly {
				m.pruneDue.Store(true)
			}
		}()
		return fn(v)
	})
}

// ensure loads v if it was made without (viewLazy, or newView alone). A
// loaded view of a held room has its generation, which is never 0; a view
// of a room not held is loaded again, which reads the same.
func (v *roomView) ensure() error {
	if v.gen != 0 {
		return nil
	}
	return v.load()
}

// streamDetail is one stream's detail from the positions held without
// text, 1 to floor and noBody (ascending, above floor), and those wanted
// (ascending): the floor x is the longest run from 1 of positions without
// text and not wanted; nb and w list what is above it.
func streamDetail(epoch string, c, floor int64, noBody, wanted []int64) store.StreamDetail {
	d := store.StreamDetail{E: epoch, C: c, W: wanted}
	if len(wanted) > 0 && wanted[0] <= floor {
		d.X = wanted[0] - 1
		for n := d.X + 1; n <= floor; n++ {
			d.NB = append(d.NB, n)
		}
		d.NB = append(d.NB, noBody...)
		return d
	}
	d.X = floor
	i := 0
	for i < len(noBody) && noBody[i] == d.X+1 && (len(wanted) == 0 || wanted[0] != noBody[i]) {
		d.X++
		i++
	}
	if i < len(noBody) {
		d.NB = slices.Clone(noBody[i:])
	}
	return d
}

// sum is the short form of s (PROTOCOL 4.3).
func (s summary) sum() string { return sumOf(s.digests) }

// rows is s as an observation: what a peer holds when its summary equals s
// (an author of s held nothing of has detail []).
func (s summary) rows() []store.Observation {
	var out []store.Observation
	for _, a := range s.authors {
		out = append(out, store.Observation{Author: a, Digest: s.digests[a], Detail: s.detailOf(a)})
	}
	return out
}

// detailOf is author's detail, [] when nothing is held.
func (s summary) detailOf(author string) []store.StreamDetail {
	if d, ok := s.detail[author]; ok {
		return d
	}
	return []store.StreamDetail{}
}
