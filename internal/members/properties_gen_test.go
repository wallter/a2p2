package members

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
)

var machinesUnderTest = []string{"A", "B", "C", "D"}

func deep() bool { return os.Getenv("A2P2_MODEL_DEEP") == "1" }

type history struct {
	es   []entry
	key  string
	last map[string]entry
}

func (h history) ids() []string {
	out := make([]string, len(h.es))
	for i, e := range h.es {
		out[i] = e.ID
	}
	return out
}

func (h history) with(e entry) history {
	n := history{es: append(append([]entry(nil), h.es...), e), last: map[string]entry{}}
	for k, v := range h.last {
		n.last[k] = v
	}
	n.last[e.Author] = e
	ids := n.ids()
	sort.Strings(ids)
	n.key = strings.Join(ids, ",")
	return n
}

func downsets(es []entry, must string) [][]entry {
	idx := map[string]int{}
	for i, e := range es {
		idx[e.ID] = i
	}
	need := make([]uint32, len(es))
	for i, e := range es {
		for _, p := range e.Parents {
			need[i] |= 1 << idx[p]
		}
	}
	var out [][]entry
	for mask := uint32(1); mask < 1<<len(es); mask++ {
		if mask&1 == 0 || (must != "" && mask&(1<<idx[must]) == 0) {
			continue
		}
		ok := true
		for i := range es {
			if mask&(1<<i) != 0 && need[i]&^mask != 0 {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		var d []entry
		for i := range es {
			if mask&(1<<i) != 0 {
				d = append(d, es[i])
			}
		}
		out = append(out, d)
	}
	return out
}

type cache map[string]*State

func (c cache) resolve(rules ruleSet, es []entry) State {
	return rules.resolveShared(es, c, rootOf(es))
}

func rootOf(es []entry) string {
	for _, e := range es {
		if e.Kind == kCreate {
			return e.ID
		}
	}
	return ""
}

func idsOf(es []entry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.ID
	}
	return out
}

func machinesOf(h history) []string {
	m := map[string]bool{}
	for _, x := range machinesUnderTest {
		m[x] = true
	}
	for _, e := range h.es {
		m[e.Author] = true
		if e.Target != "" {
			m[e.Target] = true
		}
	}
	return sortedKeys(m)
}

func honestNext(rules ruleSet, h history, c cache) []entry {
	var out []entry
	ms := machinesOf(h)
	for _, u := range ms {
		prev := h.last[u]
		for _, d := range downsets(h.es, prev.ID) {
			p := c.resolve(rules, d)
			if !p.admins[u] {
				continue
			}
			for _, x := range ms {
				if x == u {
					continue
				}
				base := entry{Author: u, Seq: prev.Seq + 1, Prev: prev.ID, Parents: idsOf(d), Target: x}
				if !p.members[x] {
					e := base
					e.Kind = kAdd
					out = append(out, newEntry(e))
				}
				if !p.admins[x] {
					e := base
					e.Kind = kAdmin
					out = append(out, newEntry(e))
				}
				if p.members[x] {
					e := base
					e.Kind = kRemove
					out = append(out, newEntry(e))
				}
			}
		}
	}
	return out
}

func extend(rules ruleSet, start history, n int, c cache) [][]history {
	levels := [][]history{{start}}
	for i := 0; i < n; i++ {
		seen := map[string]bool{}
		var next []history
		for _, h := range levels[i] {
			for _, e := range honestNext(rules, h, c) {
				nh := h.with(e)
				if !seen[nh.key] {
					seen[nh.key] = true
					next = append(next, nh)
				}
			}
		}
		levels = append(levels, next)
	}
	return levels
}

func honestHistories(rules ruleSet, n int, c cache) [][]history {
	root := newEntry(entry{Author: "A", Seq: 1, Kind: kCreate})
	return extend(rules, history{}.with(root), n, c)
}

func bound() int {
	if deep() {
		return 5
	}
	return 4
}

var (
	histCacheMu sync.Mutex
	histCache   = map[int][][]history{}
)

func histories(t *testing.T) [][]history {
	n := bound()
	histCacheMu.Lock()
	defer histCacheMu.Unlock()
	if h, ok := histCache[n]; ok {
		return h
	}
	h := honestHistories(final, n, cache{})
	total := 0
	for _, l := range h {
		total += len(l)
	}
	t.Logf("%d honest histories up to %d entries after create", total, n)
	histCache[n] = h
	return h
}

func describe(es []entry) string {
	var b strings.Builder
	name := map[string]string{}
	for i, e := range es {
		name[e.ID] = fmt.Sprintf("e%d", i)
	}
	for _, e := range es {
		var ps []string
		for _, p := range e.Parents {
			ps = append(ps, name[p])
		}
		fmt.Fprintf(&b, "  %s: %s#%d %s %s seen=%v\n", name[e.ID], e.Author, e.Seq, e.Kind, e.Target, ps)
	}
	return b.String()
}

func ancestorsOf(es []entry) map[string]map[string]bool {
	by := map[string]entry{}
	for _, e := range es {
		by[e.ID] = e
	}
	anc := map[string]map[string]bool{}
	var walk func(string) map[string]bool
	walk = func(id string) map[string]bool {
		if a, ok := anc[id]; ok {
			return a
		}
		a := map[string]bool{}
		for _, p := range by[id].Parents {
			a[p] = true
			for q := range walk(p) {
				a[q] = true
			}
		}
		anc[id] = a
		return a
	}
	for _, e := range es {
		walk(e.ID)
	}
	return anc
}

func sawFork(es []entry, past map[string]bool, author string) bool {
	at := map[int64]string{}
	for _, e := range es {
		if e.Author != author || !past[e.ID] {
			continue
		}
		if o, ok := at[e.Seq]; ok && o != e.ID {
			return true
		}
		at[e.Seq] = e.ID
	}
	return false
}
