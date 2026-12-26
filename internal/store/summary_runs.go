// Positions without text as runs from a first to a last one, brought up to date
// with changes. Pure: no database.

package store

import (
	"cmp"
	"slices"
)

type span struct{ lo, hi int64 }

type missingText struct {
	seq     int64
	id      string
	created int64
}

type streamText struct {
	runs    []span
	missing []missingText
}

type roomText map[[2]string]*streamText

type change struct {
	seq     int64
	reason  string
	id      string
	created int64
}

func (rt roomText) with(notes []textNote) roomText {
	by := map[[2]string]map[int64]change{}
	for _, n := range notes {
		k := [2]string{n.author, n.epoch}
		if by[k] == nil {
			by[k] = map[int64]change{}
		}
		by[k][n.seq] = change{n.seq, n.reason, n.id, n.created}
	}
	out := make(roomText, len(rt)+len(by))
	for k, st := range rt {
		out[k] = st
	}
	for k, m := range by {
		cs := make([]change, 0, len(m))
		for _, c := range m {
			cs = append(cs, c)
		}
		slices.SortFunc(cs, func(a, b change) int { return cmp.Compare(a.seq, b.seq) })
		var old streamText
		if st := rt[k]; st != nil {
			old = *st
		}
		st := &streamText{runs: mergeRuns(old.runs, cs), missing: mergeMissing(old.missing, cs)}
		if len(st.runs) == 0 {
			delete(out, k)
		} else {
			out[k] = st
		}
	}
	return out
}

func mergeRuns(runs []span, cs []change) []span {
	out := make([]span, 0, len(runs)+len(cs))
	push := func(lo, hi int64) {
		if n := len(out); n > 0 && out[n-1].hi+1 >= lo {
			out[n-1].hi = max(out[n-1].hi, hi)
			return
		}
		out = append(out, span{lo, hi})
	}
	j := 0
	for _, r := range runs {
		for ; j < len(cs) && cs[j].seq < r.lo; j++ {
			if cs[j].reason != ReasonLive {
				push(cs[j].seq, cs[j].seq)
			}
		}
		lo := r.lo
		for ; j < len(cs) && cs[j].seq <= r.hi; j++ {
			if cs[j].reason == ReasonLive {
				if lo < cs[j].seq {
					push(lo, cs[j].seq-1)
				}
				lo = cs[j].seq + 1
			}
		}
		if lo <= r.hi {
			push(lo, r.hi)
		}
	}
	for ; j < len(cs); j++ {
		if cs[j].reason != ReasonLive {
			push(cs[j].seq, cs[j].seq)
		}
	}
	return out
}

func mergeMissing(ms []missingText, cs []change) []missingText {
	out := make([]missingText, 0, len(ms))
	i := 0
	for _, c := range cs {
		for ; i < len(ms) && ms[i].seq < c.seq; i++ {
			out = append(out, ms[i])
		}
		if i < len(ms) && ms[i].seq == c.seq {
			i++
		}
		if c.reason == ReasonMissing {
			out = append(out, missingText{c.seq, c.id, c.created})
		}
	}
	return append(out, ms[i:]...)
}

func expandMerged(runs []span, extra []int64, contig int64) []int64 {
	var out []int64
	j := 0
	for _, r := range runs {
		for n := r.lo; n <= min(r.hi, contig); n++ {
			for ; j < len(extra) && extra[j] < n; j++ {
				out = append(out, extra[j])
			}
			out = append(out, n)
		}
	}
	return append(out, extra[j:]...)
}
