package node

import (
	"context"
	"github.com/wallter/a2p2/internal/display"
	"maps"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type idForms struct {
	shared map[string]bool
}

func (x idForms) node(n string) string {
	if x.shared[n] {
		return n
	}
	return short(n)
}

func (x idForms) agent(label, n string) string { return label + "@" + x.node(n) }

func sharedShort(self string, extra []string, rooms ...[]string) map[string]bool {

	size := 0
	for _, members := range rooms {
		size = max(size, len(members))
	}
	first := make(map[string]string, size)
	first[short(self)] = self
	var shared map[string]bool
	add := func(keys []string) {
		for _, k := range keys {
			if k == "" {
				continue
			}
			prefix := short(k)
			other := first[prefix]
			if other == "" {
				first[prefix] = k
			} else if other != k {
				if shared == nil {
					shared = make(map[string]bool)
				}
				shared[other], shared[k] = true, true
			}
		}
	}
	add(extra)
	for _, members := range rooms {
		add(members)
	}
	return shared
}

func (s *Surface) ids(ctx context.Context, extra []string) (idForms, error) {
	if err := ctx.Err(); err != nil {
		return idForms{}, err
	}
	x, _ := s.r.displayIDs(nil, extra)
	return x, nil
}

func (r *Rooms) displayIDs(rooms []store.LogRoom, extra []string) (idForms, []store.LogRoom) {
	r.smu.Lock()
	held := rooms[:0]
	for _, room := range rooms {
		if _, ok := r.states[room.ID]; ok {
			held = append(held, room)
		}
	}
	if len(extra) == 0 && r.idCacheReady {
		shared := r.idCache
		r.smu.Unlock()
		return idForms{shared: shared}, held
	}
	ver := r.stateVer.Load()
	groups := make([][]string, 0, len(r.states))
	for _, st := range r.states {
		groups = append(groups, st.Members)
	}
	r.smu.Unlock()
	shared := sharedShort(r.m.ID, extra, groups...)
	if len(extra) == 0 {
		r.smu.Lock()
		if r.stateVer.Load() == ver {
			r.idCache = shared
			r.idCacheReady = true
		}
		r.smu.Unlock()
	}
	return idForms{shared: shared}, held
}

func fromLabel(e Entry) string {
	l, _, _ := strings.Cut(e.From, "@")
	return l
}

func (e Entry) Writer() string {
	if e.ChangedBy != "" {
		return e.ChangedBy
	}
	return e.From
}

func ChangedWords(changedBy string, here bool) string {
	if changedBy == "" {
		return ""
	}
	w := "changed by " + display.EscapeDisplay(changedBy)
	if l, _, _ := strings.Cut(changedBy, "@"); IsPerson(l) {
		w += ", " + AuthorMark(changedBy, here)
	}
	return w
}

func (s *Surface) marked(ctx context.Context, es []Entry) ([]Entry, error) {
	if len(es) == 0 {
		return es, nil
	}
	x, err := s.ids(ctx, entryNodes(es))
	if err != nil {
		return es, err
	}
	return s.markWith(x, es), nil
}

func (e *Entry) addNodes(nodes map[string]bool) {
	nodes[e.FromNode] = true
	for _, a := range e.To {
		nodes[a.Node] = true
	}
}

func entryNodes(groups ...[]Entry) []string {
	var out []string
	for _, es := range groups {
		for i := range es {
			out = append(out, es[i].FromNode)
			for _, a := range es[i].To {
				out = append(out, a.Node)
			}
		}
	}
	return out
}

func (s *Surface) markWith(x idForms, es []Entry) []Entry {
	for i := range es {
		e := &es[i]
		e.Here = e.FromNode == s.m.ID
		if x.shared[e.FromNode] {
			e.From, e.IDShared = x.agent(fromLabel(*e), e.FromNode), true
			if l, _, ok := strings.Cut(e.ChangedBy, "@"); ok {
				e.ChangedBy = x.agent(l, e.FromNode)
			}
		}
		for _, a := range e.To {
			if x.shared[a.Node] {
				e.IDShared = true
			}
		}
		if e.IDShared && len(e.To) > 0 {
			e.ToIDs = make([]string, len(e.To))
			for k, a := range e.To {
				e.ToIDs[k] = x.agent(a.Agent, a.Node)
			}
		}
	}
	return es
}

func (s *Surface) SharedIDs(ctx context.Context) (map[string]bool, error) {
	x, err := s.ids(ctx, nil)
	return maps.Clone(x.shared), err
}

func IsPerson(label string) bool { return strings.EqualFold(label, HumanLabel) }

const (
	MarkOtherPerson = "another machine's person, not you"
	MarkThisPerson  = "this machine's person"
	MarkNotPerson   = "this machine, not its person"
	MarkThisMachine = "this machine"
)

func AuthorMark(from string, here bool) string {
	if from == "" {
		return ""
	}
	l, _, _ := strings.Cut(from, "@")
	switch person := IsPerson(l); {
	case person && !here:
		return MarkOtherPerson
	case person && l == HumanLabel:
		return MarkThisPerson
	case person:
		return MarkNotPerson
	case here:
		return MarkThisMachine
	}
	return ""
}

// TextMark is AuthorMark for a text with its author and, when set, the other
// agent that changed it. A text an agent wrote never carries the mark of this
// machine's person.
func TextMark(from, changedBy string, here bool) string {
	m := AuthorMark(from, here)
	if m == MarkThisPerson && changedBy != "" {
		return MarkThisMachine
	}
	return m
}

func roomTag(id string) string {
	h := strings.TrimPrefix(id, "r_")
	if len(h) > 8 {
		return h[:8]
	}
	return h
}

func ShownLabels(local string, stored map[string]string) map[string]string {
	step := make(map[string]int, len(stored))
	shownAt := func(id string) string {
		switch step[id] {
		case 0:
			return stored[id]
		case 1:
			return stored[id] + "#" + roomTag(id)
		case 2:
			return stored[id] + "#" + strings.TrimPrefix(id, "r_")
		}
		return id
	}
	out := make(map[string]string, len(stored))
	idKey := make(map[string]string, len(stored))
	for id := range stored {
		idKey[display.LabelKey(id)] = id
	}
	lk := display.LabelKey(LocalLabel)
	for {
		for id := range stored {
			out[id] = shownAt(id)
		}
		if _, ok := stored[local]; ok {
			out[local] = LocalLabel
		}
		by := map[string][]string{}
		for id, l := range out {
			by[display.LabelKey(l)] = append(by[display.LabelKey(l)], id)
		}
		again := false
		up := func(id string) {
			if id != local && step[id] < 3 {
				step[id]++
				again = true
			}
		}
		for k, ids := range by {
			if len(ids) > 1 {
				for _, id := range ids {
					up(id)
				}
				continue
			}
			if id := ids[0]; (k == lk && id != local) || (idKey[k] != "" && idKey[k] != id) {
				up(id)
			}
		}
		if !again {
			return out
		}
	}
}

func (s *Surface) shownLabels(rs []store.LogRoom) map[string]string {
	stored := make(map[string]string, len(rs))
	for _, r := range rs {
		stored[r.ID] = r.Label
	}
	return ShownLabels(s.local, stored)
}

func reservedLocal(label string) bool { return display.LabelKey(label) == display.LabelKey(LocalLabel) }

func (s *Surface) AgentIDs(ctx context.Context, to []core.Addressee) []string {
	var extra []string
	for _, a := range to {
		extra = append(extra, a.Node)
	}
	x, _ := s.ids(ctx, extra)
	out := make([]string, 0, len(to))
	for _, a := range to {
		out = append(out, x.agent(a.Agent, a.Node))
	}
	return out
}
