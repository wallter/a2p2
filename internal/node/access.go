package node

import (
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

func (r *Rooms) recordPlan(st members.State, look func(string) *core.VerifiedEntry, rec *core.VerifiedRecord,
	now time.Time) func(*store.Reader) (store.RecordPlan, error) {
	f := rec.Fields()
	author, id := rec.Author(), rec.ID()
	if author != r.m.ID && !slices.Contains(st.Admitted, author) {
		return nil
	}
	perm, member := st.Permissions[r.m.ID]
	from := readFrom(perm, look)
	var last *readFront
	if !member {
		if fr, ok := r.frontiers()[f.Room]; ok {
			last = &fr
		}
	}
	return func(rd *store.Reader) (store.RecordPlan, error) {
		p := store.RecordPlan{Now: now, Steady: r.m.clock.steady()}
		switch {
		case author == r.m.ID:
			return p, nil
		case !member:
			p.Text = store.TextHidden

			if last != nil && slices.Contains(last.From[author], id) {
				a := r.access(rd, f.Room, last.perm, last.From)
				p.Access = &a
			}
			return p, nil
		}
		v := r.m.newView(rd, f.Room, now)
		var err error
		if p.Text, err = textAccess(v, perm, author, f, id); err != nil {
			return p, err
		}
		if slices.Contains(from[author], id) || slices.Contains(perm.From[author], id) {
			a := r.access(rd, f.Room, perm, from)
			p.Access = &a
		}
		return p, nil
	}
}

func readFrom(perm members.Permission, look func(string) *core.VerifiedEntry) map[string][]string {
	out := map[string][]string{}
	for _, g := range perm.Grants {
		v := look(g)
		if v == nil {
			continue
		}
		for a, ids := range v.Fields().From {
			for _, id := range ids {
				if !slices.Contains(out[a], id) {
					out[a] = append(out[a], id)
				}
			}
		}
	}
	return out
}

func (r *Rooms) access(rd *store.Reader, room string, perm members.Permission, from map[string][]string) store.Access {
	var v *roomView
	view := func() (*roomView, error) {
		if v == nil {
			x := r.m.newView(rd, room, time.Time{})
			if err := x.load(); err != nil {
				return nil, err
			}
			v = x
		}
		return v, nil
	}

	starts := make(map[string]map[string]int64)
	return store.Access{
		Readable: func(author string, f core.RecordFields, id string) (store.TextAccess, error) {
			if author == r.m.ID {
				return store.TextReadable, nil
			}
			x, err := view()
			if err != nil {
				return store.TextHidden, err
			}
			return textAccess(x, perm, author, f, id)
		},
		Frontier: func(s store.Stream) (int64, error) {
			heads := from[s.Author]
			if len(heads) == 0 {
				return 0, nil
			}
			positions, ok := starts[s.Author]
			if !ok {
				x, err := view()
				if err != nil {
					return 0, err
				}
				positions, err = frontier(x, s.Author, heads)
				if err != nil {
					return 0, err
				}
				starts[s.Author] = positions
			}
			return positions[s.Epoch], nil
		},
	}
}

func textAccess(v *roomView, perm members.Permission, author string, f core.RecordFields, id string) (store.TextAccess, error) {
	switch {
	case perm.All:
		return store.TextReadable, nil
	case perm.Closed:
		return store.TextHidden, nil
	}

	if err := v.ensure(); err != nil {
		return store.TextHidden, err
	}
	x := &rec{f: f, id: id, author: author}
	undecided := false
	for _, head := range perm.From[author] {
		h, err := v.get(head)
		if err != nil {
			return store.TextHidden, err
		}
		if h == nil || h.author != author {
			undecided = true
			continue
		}
		if h.id == id || v.descends(h, x) {
			return store.TextHidden, nil
		}
	}
	if undecided {
		return store.TextUndecided, nil
	}
	return store.TextReadable, nil
}

func frontier(v *roomView, author string, heads []string) (map[string]int64, error) {
	positions := make(map[string]int64)
	for _, id := range heads {
		h, err := v.get(id)
		if err != nil || h == nil || h.author != author {
			return nil, err
		}
		v.includeHistory(positions, h)
	}
	return positions, nil
}
