package node

import (
	"context"
	"errors"
	"slices"

	"github.com/wallter/a2p2/internal/store"
)

type RoomLevel struct {
	Room  string
	Label string
	Level string
}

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

func (s *Surface) Levels(ctx context.Context, agent, room, level string) ([]RoomLevel, error) {
	label, err := s.label(agent)
	if err != nil {
		return nil, err
	}
	if level != "" {
		if err := checkSetLevel(label, level); err != nil {
			return nil, err
		}
		if room == "" {
			rs, err := s.m.SetLevels(ctx, nil, label, level, true)
			if err != nil {
				return nil, s.notRegistered(label, err)
			}
			for i, r := range rs {
				if r.ID == s.local {
					copy(rs[1:i+1], rs[:i])
					rs[0] = r
					break
				}
			}
			shown := s.shownLabels(rs)
			out := make([]RoomLevel, 0, len(rs))
			for _, r := range rs {
				out = append(out, RoomLevel{Room: r.ID, Label: shown[r.ID], Level: level})
			}
			return out, nil
		}
	}
	rs, err := s.rooms(ctx, room)
	if err != nil {
		return nil, err
	}
	out := make([]RoomLevel, 0, len(rs))
	if level != "" {
		ids := make([]string, len(rs))
		for i, r := range rs {
			ids[i] = r.ID
		}
		if _, err := s.m.SetLevels(ctx, ids, label, level, false); err != nil {
			return nil, s.notRegistered(label, err)
		}
		for _, r := range rs {
			out = append(out, RoomLevel{Room: r.ID, Label: r.Label, Level: level})
		}
		return out, nil
	}
	for _, r := range rs {
		l, err := s.m.Level(ctx, r.ID, label)
		if err != nil {
			return nil, s.notRegistered(label, err)
		}
		out = append(out, RoomLevel{Room: r.ID, Label: r.Label, Level: l})
	}
	return out, nil
}

func (s *Surface) Skipped(ctx context.Context, agent, room, before string, limit int) ([]Entry, error) {
	label, err := s.label(agent)
	if err != nil {
		return nil, err
	}
	es, err := s.skipped(ctx, label, ViewOpts{Room: room, Before: before, Limit: limit})
	if err != nil {
		return nil, err
	}
	if _, err := s.showed(ctx, label, es, false); err != nil {
		return nil, err
	}
	return es, nil
}

func (s *Surface) skipped(ctx context.Context, label string, o ViewOpts) ([]Entry, error) {
	before := o.Before
	limit, err := historyLimit(o.Limit)
	if err != nil {
		return nil, err
	}
	rs, err := s.rooms(ctx, o.Room)
	if err != nil {
		return nil, err
	}
	if err := s.resolveIDs(ctx, &before); err != nil {
		return nil, err
	}
	var at *entryPosition
	if before != "" {
		broom, err := s.roomOf(ctx, before)
		if err == nil {
			err = s.m.viewWith(ctx, broom, (*roomView).loadMembers, func(v *roomView) error {
				h, err := placeOf(v, broom, before, "this machine's rooms")
				if err == nil {
					pos := v.keep(h).position()
					at = &pos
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
		es, err := s.m.skippedPage(ctx, r.ID, label, at, limit, o.window())
		if err != nil {
			return nil, s.notRegistered(label, err)
		}
		if len(es) == 0 {
			continue
		}
		for i := range es {
			es[i].Skipped = true
			es[i].RoomLabel = r.Label
		}
		if len(out) == 0 {
			out = es
		} else {
			out = newestHistory(out, es, limit)
		}
	}

	out, err = s.marked(ctx, out)
	if err == nil {
		err = s.markShortShared(ctx, out)
	}
	return out, err
}

// NewRoomLevel is the level a room the agent gets later starts at.
func (s *Surface) NewRoomLevel(ctx context.Context, agent string) (string, error) {
	label, err := s.label(agent)
	if err != nil || IsPerson(label) {
		return "", err
	}
	ls, err := s.m.st.Levels(ctx)
	for _, l := range ls {
		if l.Agent == label && l.Room == store.DefaultLevelRoom {
			return l.Level, err
		}
	}
	return store.LevelAddressed, err
}

func (s *Surface) AgentLevels(ctx context.Context) ([]store.AgentLevel, error) {
	ls, err := s.m.st.Levels(ctx)
	for i := range ls {
		ls[i].Agent = s.agentID(ls[i].Agent, s.m.ID)
	}
	return ls, err
}

// compactLevels says the same in fewer rows. An agent registered before D165
// has no default row, and got one of `addressed` for every room since. It gets
// that as its default, which is what its next room starts at too, and a row
// for each of the held rooms that stayed at `all`. The rows come sorted by agent.
func compactLevels(ls []store.AgentLevel, held []string) []store.AgentLevel {
	out := make([]store.AgentLevel, 0, len(ls))
	for len(ls) > 0 {
		agent := ls[0].Agent
		n := slices.IndexFunc(ls, func(l store.AgentLevel) bool { return l.Agent != agent })
		if n < 0 {
			n = len(ls)
		}
		mine := ls[:n]
		ls = ls[n:]
		short := []store.AgentLevel{{Agent: agent, Room: store.DefaultLevelRoom, Level: store.LevelAddressed}}
		named := map[string]bool{}
		for _, l := range mine {
			named[l.Room] = true
			if l.Level != store.LevelAddressed {
				short = append(short, l)
			}
		}
		for _, room := range held {
			if !named[room] {
				short = append(short, store.AgentLevel{Agent: agent, Room: room, Level: store.LevelAll})
			}
		}
		if named[store.DefaultLevelRoom] || len(short) >= len(mine) {
			short = mine
		}
		out = append(out, short...)
	}
	return out
}
