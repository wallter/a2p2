package node

import (
	"context"
	"errors"
	"slices"
	"sort"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func marked(r *rec) (bool, bool) {
	switch r.reason {
	case store.ReasonLive:
		return core.MarkedForEveryone(r.f.Text), true
	case store.ReasonMissing:
		return false, false
	}
	return false, true
}

func admits(level string, r *rec) bool {
	switch level {
	case store.LevelAddressed:
		if len(r.f.To) > 0 {
			return true
		}
		m, known := marked(r)
		return m || !known
	case store.LevelNone:
		return false
	}
	return true
}

func (g *agentState) listed(r *rec) bool {
	_, a := g.receipts[r.id]
	_, b := g.receipts["x:"+r.id]
	return a || b
}

func (g *agentState) keptOut(r *rec) bool {
	return !g.listed(r) && (!admits(g.level, r) || g.skip[r.id])
}

func (v *roomView) unconfirmed(g *agentState, agent string, r *rec) (bool, error) {
	for _, k := range []string{r.id, expiredMark + r.id} {
		if seen, err := g.confirmed(k); err != nil || seen {
			return false, err
		}
	}
	done, err := v.handledByAgent(r.id, agent)
	return !done, err
}

// forAgent visits every message to the agent since its time in the room began,
// also those that the walk of the inbox passed.
func (v *roomView) forAgent(g *agentState, agent string, fn func(*rec) error) error {
	mail, done := v.openMail(agent, g.version)
	defer done()
	for _, s := range v.streams {
		k := streamKey{s.Author, s.Epoch}
		if u, err := v.unseeded(g, k); err != nil || u {
			if err != nil {
				return err
			}
			continue
		}
		for n := mail.next(k, g.early[k]+1, true); n <= s.Contig; n = mail.next(k, n+1, true) {
			r, _, err := v.readAt(mail, k, n, true)
			switch {
			case err != nil:
				return err
			case r == nil:
			case neverFor(r, v.self, agent):
				mail.note(k, n, false)
			case r.f.Kind == core.KindMessage && g.inTime(r, v.self):
				if err := fn(r); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (v *roomView) newlyAdmitted(g *agentState, agent, level string, skip func(string)) error {
	return v.forAgent(g, agent, func(r *rec) error {
		if g.listed(r) || admits(g.level, r) || !admits(level, r) {
			return nil
		}
		ok, err := v.unconfirmed(g, agent, r)
		if err == nil && ok {
			skip(r.id)
		}
		return err
	})
}

func (v *roomView) skippedFor(g *agentState, agent string, r *rec) (bool, error) {
	k := r.stream()
	if r.f.Kind != core.KindMessage || !relevant(r, v.self, agent) || !g.keptOut(r) || !g.inTime(r, v.self) {
		return false, nil
	}
	if u, err := v.unseeded(g, k); err != nil || u {
		return false, err
	}
	return v.unconfirmed(g, agent, r)
}

func (m *Machine) Level(ctx context.Context, room, agent string) (string, error) {
	var l string
	err := m.st.View(ctx, func(rd *store.Reader) error {
		if err := requireRegistered(rd, agent); err != nil {
			return err
		}
		var err error
		l, err = rd.Level(agent, room)
		return err
	})
	return l, err
}

func (m *Machine) SetLevel(ctx context.Context, room, agent, level string) error {
	_, err := m.SetLevels(ctx, []string{room}, agent, level)
	return err
}

// SetLevels sets the agent's level in the given rooms, or with nil in every
// room and for later ones. It returns the rooms held if rooms is nil.
func (m *Machine) SetLevels(ctx context.Context, rooms []string, agent, level string) ([]store.LogRoom, error) {
	if !store.ValidLevel(level) {
		return nil, userErr("level is all, addressed or none")
	}
	if err := checkAgent(agent); err != nil {
		return nil, err
	}
	if err := m.pruneIfDue(ctx); err != nil {
		return nil, err
	}
	now := m.now()
	var expiredByClock bool
	held, err := m.st.SetLevels(ctx, agent, rooms, level, func(rd *store.Reader, room string) (skip []string, err error) {
		v := m.newView(rd, room, now)
		defer func() { expiredByClock = expiredByClock || v.expiry.clockOnly }()
		if err := v.load(); err != nil {
			return nil, err
		}
		if err := v.requireAgent(agent); err != nil {
			return nil, err
		}
		g, err := v.agent(agent)
		if err != nil {
			return nil, err
		}
		err = v.newlyAdmitted(g, agent, level, func(id string) { skip = append(skip, id) })
		return skip, err
	})
	if expiredByClock {
		m.pruneDue.Store(true)
	}
	if err != nil {
		return nil, err
	}
	for _, r := range held {
		m.wakes.touchInbox(r.ID, agent)
	}
	for _, room := range rooms {
		m.wakes.touchInbox(room, agent)
	}
	return held, nil
}

func (m *Machine) Skipped(ctx context.Context, room, agent string) ([]Entry, error) {
	return m.skippedPage(ctx, room, agent, nil, 0, viewWindow{})
}

var errCounted = errors.New("counted enough")

// countSkipped counts what Skipped lists, up to MaxLeftOut. The answer is kept
// until the room, the agent's reading state or the age of a text changes it.
func (m *Machine) countSkipped(ctx context.Context, room, agent string) (n int, err error) {
	err = m.readView(ctx, room, func(v *roomView) error {
		size, err := v.rd.RoomSize(room)
		if err != nil {
			return err
		}
		if kept, ok := v.keptOutAt(agent, size); ok {
			n = kept
			return nil
		}
		if err := v.loadForEntries(); err != nil {
			return err
		}
		g, err := v.agent(agent)
		if err != nil {
			return err
		}
		sure := true
		if g.level != store.LevelAll || len(g.skip) > 0 {
			if err := v.loadStreams(); err != nil {
				return err
			}
			err = v.forAgent(g, agent, func(r *rec) error {
				if !g.keptOut(r) || r.reason != store.ReasonLive {
					sure = sure && r.reason != store.ReasonMissing // its text may still come
					return nil
				}
				ok, err := v.unconfirmed(g, agent, r)
				if ok {
					n++
				}
				if err == nil && n >= MaxLeftOut {
					return errCounted
				}
				return err
			})
		}
		if sure && ctx.Err() == nil && (err == nil || errors.Is(err, errCounted)) {
			v.noteKeptOut(g, size, n)
		}
		return err
	})
	if errors.Is(err, errCounted) {
		err = nil
	}
	return n, err
}

func (m *Machine) skippedPage(ctx context.Context, room, agent string, before *entryPosition, limit int, window viewWindow) ([]Entry, error) {
	var out []Entry
	err := m.viewWith(ctx, room, (*roomView).loadForEntries, func(v *roomView) error {
		if err := v.requireAgent(agent); err != nil {
			return err
		}
		g, err := v.agent(agent)
		if err != nil {
			return err
		}
		if g.level == store.LevelAll && len(g.skip) == 0 {
			return nil
		}
		if err := v.loadStreams(); err != nil {
			return err
		}
		var candidates []*rec
		err = v.forAgent(g, agent, func(r *rec) error {
			if (before == nil || r.position().before(*before)) && g.keptOut(r) {
				candidates = append(candidates, r)
			}
			return nil
		})
		if err != nil {
			return err
		}
		sort.Slice(candidates, func(i, j int) bool { return candidates[i].position().before(candidates[j].position()) })
		full := false
		for i := len(candidates) - 1; i >= 0; i-- {
			r := candidates[i]
			ok, err := v.unconfirmed(g, agent, r)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			item, err := v.threadItem(r)
			if err != nil {
				return err
			}
			if item.h == nil {
				continue
			}
			e, err := v.header(item)
			if err != nil {
				return err
			}

			if !full {
				if err := v.details(&e); err != nil {
					return err
				}
				full = !window.more(&e, len(out)+1)
			}
			if len(out) == 0 && limit > 0 {
				out = make([]Entry, 0, min(limit, i+1))
			}
			out = append(out, e)
			if limit > 0 && len(out) == limit {
				break
			}
		}
		slices.Reverse(out)
		return nil
	})
	return out, err
}
