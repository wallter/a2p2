package node

import (
	"context"
	"slices"

	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

type summary struct {
	authors []string
	detail  map[string][]wire.StreamDetail
	digests map[string]string
}

func (r *Rooms) summarize(v *roomView, st members.State) (summary, error) {
	s := summary{authors: slices.Sorted(slices.Values(st.Admitted)), detail: map[string][]wire.StreamDetail{},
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

			r.m.pruneDue.Store(true)
		}
		var wanted []int64
		for i, n := range row.Missing {
			if !member && row.Author != r.m.ID {
				break
			}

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
		s.digests[a] = wire.Digest(d)
	}
	return s, nil
}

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

func (v *roomView) ensure() error {
	if v.gen != 0 {
		return nil
	}
	return v.load()
}

func streamDetail(epoch string, c, floor int64, noBody, wanted []int64) wire.StreamDetail {
	d := wire.StreamDetail{E: epoch, C: c, W: wanted}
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

func (s summary) sum() string { return wire.Sum(s.digests) }

func (s summary) rows() []store.Observation {
	var out []store.Observation
	for _, a := range s.authors {
		out = append(out, store.Observation{Author: a, Digest: s.digests[a], Detail: s.detailOf(a)})
	}
	return out
}

func (s summary) detailOf(author string) []wire.StreamDetail {
	if d, ok := s.detail[author]; ok {
		return d
	}
	return []wire.StreamDetail{}
}

func differingAuthors(own summary, resp *wire.PullResponse) []string {
	var out []string
	for _, a := range resp.Authors {
		if own.digests[a] != resp.Digests[a] {
			if _, ok := slices.BinarySearch(own.authors, a); ok {
				out = append(out, a)
			}
		}
	}
	slices.Sort(out)
	return out
}
