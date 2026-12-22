package node

import (
	"context"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/store"
)

const (
	MaxInboxRooms = 64

	MaxInboxFilters = 16

	MaxInboxFilterBytes = 256

	ThreadNone = "none"
)

type inboxFilter struct {
	rooms      []string
	after      *Entry
	from       []fromSel
	first      []string
	notFirst   []string
	signalOnly bool
	mark       bool
}

type fromSel struct{ label, node string }

func (f inboxFilter) active() bool {
	return f.mark || f.after != nil || len(f.from) > 0 || len(f.first) > 0 || len(f.notFirst) > 0
}

func (o InboxOpts) checkFilters() error {
	if len(o.Rooms) > 0 && (o.Level != "" || o.Thread != "") {
		return userErr("rooms cannot be combined with level or thread")
	}
	if o.Level != "" && (o.Thread != "" || o.ThreadAfter != "" || o.OtherAfter != "") {
		return userErr("level sets a level and reads: leave out thread")
	}
	if o.Snapshot && (o.Mark || o.Level != "" || o.Thread != "" || o.ThreadAfter != "" || o.OtherAfter != "" || o.MaxBytes != 0 || o.Ceiling != 0) {
		return userErr("snapshot takes no wait_mark, level, thread, max_bytes or ceiling: it lists unread mail and records nothing shown")
	}
	if o.SignalOnly && !o.Mark {
		return userErr("signal_only requires wait_mark")
	}
	if o.Mark && (o.After != "" || o.MaxBytes != 0 || o.Ceiling != 0 || o.Limit != 0) {
		return userErr("wait_mark takes no after, limit, max_bytes or ceiling: it answers a count and the newest message")
	}
	if o.Mark && (o.Level != "" || o.Thread != "" || o.ThreadAfter != "" || o.OtherAfter != "") {
		return userErr("wait_mark takes no level and no thread")
	}
	if err := CheckInboxFilters(o.From, o.First); err != nil {
		return err
	}
	return checkFilterList("not_first", o.NotFirst)
}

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
	if err := checkFilterList("from", from); err != nil {
		return err
	}
	for _, name := range from {
		if _, m, ok := strings.Cut(name, "@"); ok && len(m) < MinMachinePrefix {
			return userErr("%q: the machine part is at least %d characters of an id a2p2 status lists", name, MinMachinePrefix)
		}
	}
	return checkFilterList("first", first)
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

func (s *Surface) filter(ctx context.Context, o InboxOpts, room string) (inboxFilter, error) {
	if err := o.checkFilters(); err != nil {
		return inboxFilter{}, err
	}
	f := inboxFilter{rooms: o.Rooms, first: normalFirst(o.First), notFirst: normalFirst(o.NotFirst)}
	var members []string
	for _, n := range o.From {
		l, m, ok := strings.Cut(n, "@")
		if !ok {
			f.from = append(f.from, fromSel{label: l})
			continue
		}
		if members == nil {
			var err error
			members, err = s.machinesOf(ctx, room, o.Rooms)
			if err != nil {
				return f, err
			}
		}
		got := machinesWithPrefix(members, m)
		switch {
		case len(got) > 1:
			return f, ambiguousMachine(n, len(got))
		case len(got) == 0:
			return f, userErr("%q names no machine of your rooms; write label@ID with one of its machines", n)
		}

		if !slices.Contains(o.From, l) {
			f.from = append(f.from, fromSel{label: l, node: got[0]})
		}
	}
	if o.After == "" {
		return f, nil
	}
	id := o.After
	if err := s.resolveIDs(ctx, &id); err != nil {
		return f, err
	}
	a, err := s.anchor(ctx, id)
	f.after = a
	return f, err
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

func (s *Surface) anchor(ctx context.Context, id string) (*Entry, error) {
	_, id = cutNotice(id)
	room, err := s.roomOf(ctx, id)
	if err != nil {
		return nil, codedErr(ErrorNotFound, "message %s is not held here: give the id of a message a read showed", id)
	}
	var a *Entry
	err = s.m.st.View(ctx, func(rd *store.Reader) error {
		h, ok, err := rd.Record(room, id)
		if err != nil || !ok {
			return err
		}
		a = recordEntry(h)
		return nil
	})
	if err == nil && a == nil {
		err = codedErr(ErrorNotFound, "message %s is not held here: give the id of a message a read showed", id)
	}
	return a, err
}

// recordEntry holds the place of a message, without its text.
func recordEntry(h store.Held) *Entry {
	f, id := h.Record.Fields(), h.Record.ID()
	return &Entry{Created: f.Created, FromNode: h.Record.Author(), Seq: f.Seq, Record: id, ID: id}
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
	if e.Kind != EntryMessage {
		return false
	}
	if f.after != nil && !entryBefore(*f.after, e) {
		return false
	}
	return f.matchesMessage(e.From, e.FromNode, e.Text)
}

func (f inboxFilter) matchesMessage(from, node, text string) bool {
	if len(f.from) > 0 && !fromMatches(from, node, f.from) {
		return false
	}
	if len(f.first) > 0 || len(f.notFirst) > 0 {
		w := firstWord(text)
		if len(f.first) > 0 && (w == "" || !slices.Contains(f.first, w)) {
			return false
		}
		if w != "" && slices.Contains(f.notFirst, w) {
			return false
		}
	}
	return true
}

func firstWord(text string) string {
	for word := range strings.FieldsSeq(text) {
		return strings.TrimSuffix(word, ":")
	}
	return ""
}

func fromMatches(from, node string, names []fromSel) bool {
	label, _, _ := strings.Cut(from, "@")
	for _, n := range names {
		if n.label == label && (n.node == "" || n.node == node) {
			return true
		}
	}
	return false
}

func (f inboxFilter) narrow(es []Entry, skip map[string]bool) []Entry {
	if !f.active() && len(skip) == 0 {
		return es
	}
	return slices.DeleteFunc(es, func(e Entry) bool {
		return skip[e.ID] || !f.match(e)
	})
}
