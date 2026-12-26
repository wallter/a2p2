package node

import (
	"context"
	"slices"
	"strings"
)

const (
	MaxInboxRooms = 64

	MaxInboxFilters = 16

	MaxInboxFilterBytes = 256
)

// inboxFilter picks messages by author and first word, in the rooms given.
type inboxFilter struct {
	rooms []string
	from  []fromSel
	first []string
}

type fromSel struct{ label, node string }

func (f inboxFilter) active() bool { return len(f.from) > 0 || len(f.first) > 0 }

func inboxRoomNames(rooms []string) ([]string, error) {
	if len(rooms) > MaxInboxRooms {
		return nil, codedErr(ErrorInvalid, "rooms takes at most %d values", MaxInboxRooms)
	}
	for _, name := range rooms {
		if strings.TrimSpace(name) == "" {
			return nil, codedErr(ErrorInvalid, "room cannot be blank")
		}
	}
	names := slices.Clone(rooms)
	slices.Sort(names)
	return slices.Compact(names), nil
}

func CheckInboxFilters(from, first []string) error {
	if err := checkFromList("from", from); err != nil {
		return err
	}
	return checkFilterList("first", first)
}

func checkFromList(field string, from []string) error {
	if err := checkFilterList(field, from); err != nil {
		return err
	}
	for _, name := range from {
		if _, m, ok := strings.Cut(name, "@"); ok && len(m) < MinMachinePrefix {
			return userErr("%q: the machine part is at least %d characters of an id that peers or a2p2 status lists", name, MinMachinePrefix)
		}
	}
	return nil
}

func checkFilterList(name string, values []string) error {
	if len(values) > MaxInboxFilters {
		return userErr("%s takes at most %d values", name, MaxInboxFilters)
	}
	for _, v := range values {
		if v == "" || len(v) > MaxInboxFilterBytes {
			return userErr("each %s value is 1 to %d bytes", name, MaxInboxFilterBytes)
		}
	}
	return nil
}

func (s *Surface) filter(ctx context.Context, o InboxOpts, room string) (f inboxFilter, err error) {
	if err := CheckInboxFilters(o.From, o.First); err != nil {
		return f, err
	}
	f = inboxFilter{rooms: o.Rooms, first: normalFirst(o.First)}
	f.from, err = s.fromSelectors(ctx, o.From, room, o.Rooms)
	return f, err
}

// fromSelectors resolves labels and label@machine among the machines of the
// rooms read.
func (s *Surface) fromSelectors(ctx context.Context, names []string, room string, rooms []string) ([]fromSel, error) {
	var out []fromSel
	var members []string
	for _, n := range names {
		l, m, ok := strings.Cut(n, "@")
		if !ok {
			out = append(out, fromSel{label: l})
			continue
		}
		if members == nil {
			var err error
			members, err = s.machinesOf(ctx, room, rooms)
			if err != nil {
				return nil, err
			}
		}
		got := machinesWithPrefix(members, m)
		switch {
		case len(got) > 1:
			return nil, ambiguousMachine(n, len(got))
		case len(got) == 0:
			return nil, userErr("%q names no machine of your rooms; write label@ID with one of its machines", n)
		}

		if !slices.Contains(names, l) {
			out = append(out, fromSel{label: l, node: got[0]})
		}
	}
	return out, nil
}

func (s *Surface) machinesOf(ctx context.Context, room string, rooms []string) ([]string, error) {
	rs, err := s.readRooms(ctx, room)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range rs {
		if !includesRoom(rooms, r.ID) {
			continue
		}
		st, err := s.r.State(r.ID)
		if err != nil {
			continue
		}
		for _, m := range st.Members {
			if !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
	}
	if !slices.Contains(out, s.m.ID) {
		out = append(out, s.m.ID)
	}
	return out, nil
}

func normalFirst(ws []string) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = strings.TrimSuffix(w, ":")
	}
	return out
}

func (f inboxFilter) match(e Entry) bool {
	if !f.active() {
		return true
	}
	return e.Kind == EntryMessage && (len(f.from) == 0 || fromMatches(e.From, e.FromNode, f.from)) &&
		(len(f.first) == 0 || slices.Contains(f.first, firstWord(e.Text)))
}

func firstWord(text string) string {
	for word := range strings.FieldsSeq(text) {
		return strings.TrimSuffix(word, ":")
	}
	return ""
}

func fromMatches(from, node string, names []fromSel) bool {
	label, _, _ := strings.Cut(from, "@")
	return slices.ContainsFunc(names, func(n fromSel) bool { return n.label == label && (n.node == "" || n.node == node) })
}
