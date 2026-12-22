// What a read with nothing to show says instead: earlier mail and the levels
// that keep mail out.

package node

import (
	"context"
	"sort"
	"strconv"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
)

const NewLabelWindow = 10 * time.Minute

const MaxEarlier = 50

const maxEarlierRooms = 3

func (s *Surface) filteredLevels(ctx context.Context, levels map[string]string) []RoomLevel {
	has := false
	for _, l := range levels {
		if l != "" && l != store.LevelAll {
			has = true
			break
		}
	}
	if !has {
		return nil
	}
	rs, err := s.readRooms(ctx, "")
	if err != nil {
		return nil
	}
	shown := s.shownLabels(rs)
	out := make([]RoomLevel, 0, len(levels))
	for _, r := range rs {
		l, ok := levels[r.ID]
		if !ok || l == "" || l == store.LevelAll {
			continue
		}
		out = append(out, RoomLevel{Room: r.ID, Label: shown[r.ID], Level: l})
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Room == s.local) != (out[j].Room == s.local) {
			return out[i].Room == s.local
		}
		if out[i].Label != out[j].Label {
			return out[i].Label < out[j].Label
		}
		return out[i].Room < out[j].Room
	})
	return out
}

func (s *Surface) earlierMessages(ctx context.Context, agent, room string, rooms ...string) (int, []EarlierRoom) {
	label, err := s.label(agent)
	if err != nil {
		return 0, nil
	}
	first, ok, err := s.m.st.FirstSeenWithoutReads(ctx, s.agentID(label, s.m.ID))
	if err != nil || !ok || s.m.now().Sub(first) > NewLabelWindow {
		return 0, nil
	}
	if room != "" {

		id, err := s.ResolveRoom(ctx, room)
		if err != nil {
			return 0, nil
		}
		return s.earlierIn(ctx, id, first), nil
	}
	rs, err := s.readRooms(ctx, "")
	if err != nil {
		return 0, nil
	}
	shown := s.shownLabels(rs)
	type held struct {
		label, id string
		n         int
	}
	var counts []held
	n := 0
	for _, r := range rs {
		if !includesRoom(rooms, r.ID) {
			continue
		}
		if c := s.earlierIn(ctx, r.ID, first); c > 0 {
			counts = append(counts, held{shown[r.ID], r.ID, c})
			n += c
		}
	}
	sort.SliceStable(counts, func(i, j int) bool { return counts[i].n > counts[j].n })
	out := make([]EarlierRoom, 0, min(len(counts), maxEarlierRooms))
	for _, c := range counts[:min(len(counts), maxEarlierRooms)] {
		sel := c.id
		if plainRoomLabel(c.label) {
			if got, err := s.resolveRoomIn(c.label, rs, shown); err == nil && got == c.id {
				sel = c.label
			}
		}
		out = append(out, EarlierRoom{Label: c.label, Select: sel, Count: c.n})
	}
	return n, out
}

func (s *Surface) earlierIn(ctx context.Context, room string, first time.Time) int {

	at := store.Place{Created: first.Truncate(time.Millisecond).Add(time.Millisecond)}
	var n int
	err := s.m.viewWith(ctx, room, (*roomView).loadMembers, func(v *roomView) error {

		resume, err := v.rd.EarlierPlaces(room, at.Created, MaxEarlier, func(p store.Place) bool {

			if store.TextExpired(p.Created, v.now) {
				v.expiry.clockOnly = true
				return false
			}
			at = p
			if !v.hidden(p.Author) {
				n++
			}
			return true
		})
		if err != nil || !resume || n == MaxEarlier {
			return err
		}
		more, err := v.walkHistory(at, MaxEarlier-n, "", nil)
		n += more
		return err
	})
	if err != nil {
		return 0
	}
	return n
}

func NewHereNote(label string, earlier int, history string) string {
	many := strconv.Itoa(earlier) + " earlier messages are"
	switch {
	case earlier >= MaxEarlier:
		many = strconv.Itoa(earlier) + " or more earlier messages are"
	case earlier == 1:
		many = "1 earlier message is"
	}
	return display.EscapeDisplay(label) + " is new here; " + many + " in " + history + "."
}

func plainRoomLabel(l string) bool {
	if l == "" {
		return false
	}
	for _, c := range l {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}
