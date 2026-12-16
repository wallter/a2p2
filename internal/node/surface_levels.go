package node

// The surfaces of reading levels (U1 to U4): an agent reads and sets its
// own level per room, reads what its level kept out (Skipped), and the page
// and status show every local agent's level. The person's own label is not
// an agent with a level: what is addressed to the person is never filtered.

import (
	"context"
	"errors"
	"slices"
	"sort"

	"github.com/wallter/a2p2/internal/store"
)

// RoomLevel is one agent's level in one room.
type RoomLevel struct {
	Room  string
	Label string
	Level string
}

// checkSetLevel refuses a level that is not one, or a level for the
// person.
func checkSetLevel(label, level string) error {
	switch {
	case !store.ValidLevel(level):
		return userErr("level is all, addressed or none")
	case label == HumanLabel:
		return userErr("the person's reading has no level: what is addressed to the person is never filtered")
	}
	return nil
}

func (s *Surface) notRegistered(label string, err error) error {
	if errors.Is(err, ErrUnknownAgent) {
		return codedErr(ErrorNotRegistered, "agent %s is not registered; call register first", s.agentID(label, s.m.ID))
	}
	return err
}

// Levels returns agent's level in room, or in every room when room is "".
// With level set, it first sets agent's level there (U2): messages held now
// that the old level kept out and the new one lets in are marked skipped,
// and nothing is marked seen.
func (s *Surface) Levels(ctx context.Context, agent, room, level string) ([]RoomLevel, error) {
	label, err := s.label(agent)
	if err != nil {
		return nil, err
	}
	if level != "" {
		if err := checkSetLevel(label, level); err != nil {
			return nil, err
		}
	}
	rs, err := s.rooms(ctx, room)
	if err != nil {
		return nil, err
	}
	out := make([]RoomLevel, 0, len(rs))
	for _, r := range rs {
		if level != "" {
			if err := s.m.SetLevel(ctx, r.ID, label, level); err != nil {
				return nil, s.notRegistered(label, err)
			}
		}
		l, err := s.m.Level(ctx, r.ID, label)
		if err != nil {
			return nil, s.notRegistered(label, err)
		}
		out = append(out, RoomLevel{Room: r.ID, Label: r.Label, Level: l})
	}
	return out, nil
}

// Skipped returns what agent's level kept out of its inbox and it has not
// confirmed, in room or in every room, oldest first (U3): the newest limit
// of them, before message before if given, so that pages reach everything
// within retention. Pages run in the order of every view (sortEntries);
// before may name a message confirmed since, whose header stays. It marks
// nothing seen; the agent may then report a message whose text it showed
// handled (Machine.Showed).
func (s *Surface) Skipped(ctx context.Context, agent, room, before string, limit int) ([]Entry, error) {
	label, err := s.label(agent)
	if err != nil {
		return nil, err
	}
	es, err := s.skipped(ctx, label, room, before, limit)
	if err != nil {
		return nil, err
	}
	if err := s.showed(ctx, label, es, false); err != nil {
		return nil, err
	}
	return es, nil
}

func (s *Surface) skipped(ctx context.Context, label, room, before string, limit int) ([]Entry, error) {
	var err error
	if limit, err = historyLimit(limit); err != nil {
		return nil, err
	}
	rs, err := s.rooms(ctx, room)
	if err != nil {
		return nil, err
	}
	if err := s.resolveIDs(ctx, &before); err != nil {
		return nil, err
	}
	var at *Entry
	if before != "" {
		broom, err := s.roomOf(ctx, before)
		if err == nil {
			err = s.m.view(ctx, broom, func(v *roomView) error {
				h, err := placeOf(v, broom, before, "this machine's rooms")
				if err == nil {
					at, err = v.render(inboxItem{h: v.keep(h), kind: EntryMessage, key: h.Record.ID()})
				}
				return err
			})
		}
		if errors.Is(err, ErrNotHeld) {
			err = codedErr(ErrorNotFound, "message %q is not held here", before)
		}
		if err != nil {
			return nil, err
		}
	}
	var out []Entry
	for _, r := range rs {
		es, err := s.m.Skipped(ctx, r.ID, label)
		if err != nil {
			return nil, s.notRegistered(label, err)
		}
		// Machine.Skipped is oldest first. Keep only the newest eligible
		// page per room and release the full list before the next room.
		if at != nil {
			es = es[:sort.Search(len(es), func(i int) bool { return !entryBefore(es[i], *at) })]
		}
		if len(es) == 0 {
			continue
		}
		es = es[max(0, len(es)-limit):]
		for i := range es {
			es[i].Skipped = true
			es[i].RoomLabel = r.Label
		}
		if len(out) == 0 {
			out = slices.Clone(es)
		} else {
			out = newestHistory(out, es, limit)
		}
	}
	// The room labels already came from the selection snapshot.
	out, err = s.marked(ctx, out)
	if err == nil {
		err = s.markShortShared(ctx, out)
	}
	return out, err
}

// AgentLevels lists every level that is not the default, with agent ids,
// for status and the page; an agent and room not listed is at "all".
func (s *Surface) AgentLevels(ctx context.Context) ([]store.AgentLevel, error) {
	ls, err := s.m.st.Levels(ctx)
	for i := range ls {
		ls[i].Agent = s.agentID(ls[i].Agent, s.m.ID)
	}
	return ls, err
}
