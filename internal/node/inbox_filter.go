package node

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

const (
	MaxInboxRooms = 64

	MaxInboxFilters = 16

	MaxInboxFilterBytes = 256

	MaxThreadCandidates = 64
	MaxThreadDepth      = 256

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
		if _, m, ok := strings.Cut(name, "@"); ok && len(m) < minMachinePrefix {
			return userErr("%q: the machine part is at least %d characters of an id a2p2 status lists", name, minMachinePrefix)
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
		f := h.Record.Fields()
		a = &Entry{Created: f.Created, FromNode: h.Record.Author(), Seq: f.Seq, Record: id, ID: id}
		return nil
	})
	if err == nil && a == nil {
		err = codedErr(ErrorNotFound, "message %s is not held here: give the id of a message a read showed", id)
	}
	return a, err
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

type threadWatch struct {
	id, room string
	thread   string
	root     bool
	anchor   *Entry
	head     string

	other     *Entry
	otherSet  bool
	otherHead string
}

func (w *threadWatch) startOther(es []Entry) {
	if w.otherSet {
		return
	}
	w.otherSet, w.otherHead = true, ThreadNone
	for _, e := range es {
		if e.Kind == EntryMessage && (w.other == nil || entryBefore(*w.other, e)) {
			c := e
			w.other, w.otherHead = &c, e.ID
		}
	}
}

func (w *threadWatch) otherArrived(es []Entry) bool {
	for _, e := range es {
		if e.Kind == EntryMessage && (w.other == nil || entryBefore(*w.other, e)) {
			return true
		}
	}
	return false
}

type visibility func(author string) bool

func (s *Surface) visibility(rd *store.Reader, room string) (visibility, error) {
	ms, err := rd.RoomMembers(room)
	if err != nil {
		return nil, err
	}
	if len(ms) == 0 {
		return func(string) bool { return true }, nil
	}
	by := map[string]store.RoomMember{}
	for _, m := range ms {
		by[m.Node] = m
	}
	return func(a string) bool { return a == s.m.ID || by[a].Admitted }, nil
}

func inBranch(rd *store.Reader, w *threadWatch, id string, memo map[string]bool) (bool, error) {
	var path []string
	cur, ok := id, false
	for depth := 0; depth <= MaxThreadDepth; depth++ {
		if v, known := memo[cur]; known {
			ok = v
			break
		}
		if cur == w.id {
			ok = true
			break
		}
		path = append(path, cur)
		p, held, err := rd.ParentOf(w.room, cur)
		if err != nil {
			return false, err
		}
		if !held || p == "" {
			break
		}
		cur = p
	}
	for _, x := range path {
		memo[x] = ok
	}
	if _, known := memo[id]; !known {
		memo[id] = ok
	}
	return memo[id], nil
}

func headEntry(h store.Head) Entry {
	return Entry{Created: h.Created, FromNode: h.Author, Seq: h.Seq, Record: h.ID, ID: h.ID}
}

func (s *Surface) candidates(rd *store.Reader, w *threadWatch, after *Entry, label string, newestFirst bool) ([]Entry, error) {
	vis, err := s.visibility(rd, w.room)
	if err != nil {
		return nil, err
	}
	var since time.Time
	if after != nil {
		since = after.Created
	}
	notAuthor, notAgent := s.m.ID, label
	if newestFirst {
		notAuthor, notAgent = "", ""
	}
	hs, err := rd.ThreadHeads(w.room, w.thread, since, notAuthor, notAgent, newestFirst, MaxThreadCandidates)
	if err != nil {
		return nil, err
	}
	memo := map[string]bool{}
	var out []Entry
	for _, h := range hs {
		e := headEntry(h)
		if !vis(h.Author) || h.Effect == store.EffectBadReference && h.ID != w.thread {
			continue
		}
		if after != nil && !entryBefore(*after, e) {
			continue
		}
		if !w.root {
			if in, err := inBranch(rd, w, h.ID, memo); err != nil {
				return nil, err
			} else if !in {
				continue
			}
		}
		out = append(out, e)
	}
	return out, nil
}

func (s *Surface) moved(ctx context.Context, w *threadWatch, label string) (bool, error) {
	var found bool
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		es, err := s.candidates(rd, w, w.anchor, label, false)
		found = len(es) > 0
		return err
	})
	return found, err
}

func (s *Surface) inScope(ctx context.Context, w *threadWatch, es []Entry) (map[string]bool, error) {
	out := map[string]bool{}
	if w == nil || len(es) == 0 {
		return out, nil
	}
	memo := map[string]bool{}
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		for _, e := range es {
			if e.Room != w.room {
				continue
			}
			switch {
			case e.ID == w.id:
				out[e.ID] = true
			case e.Thread != w.thread:
			case w.root:
				out[e.ID] = true
			default:
				in, err := inBranch(rd, w, e.ID, memo)
				if err != nil {
					return err
				}
				out[e.ID] = in
			}
		}
		return nil
	})
	return out, err
}

func (s *Surface) watchThread(ctx context.Context, agent, label string, o InboxOpts, f inboxFilter) (*threadWatch, error) {
	if o.Thread == "" {
		return nil, nil
	}
	if _, err := s.label(agent); err != nil {
		return nil, err
	}
	id := o.Thread
	if err := s.resolveIDs(ctx, &id); err != nil {
		return nil, err
	}
	_, id = cutNotice(id)
	room, err := s.roomOf(ctx, id)
	if err != nil {
		return nil, err
	}
	w := &threadWatch{id: id, room: room, thread: id, root: true}
	err = s.m.st.View(ctx, func(rd *store.Reader) error {
		h, ok, err := rd.Record(room, id)
		if err == nil && !ok {
			err = ErrNotHeld
		}
		if err == nil {
			if t := h.Record.Fields().Thread; t != "" {
				w.thread, w.root = t, false
			}
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	switch {
	case f.after != nil:
		w.anchor = f.after
	case o.ThreadAfter == ThreadNone:
	case o.ThreadAfter != "":
		after := o.ThreadAfter
		if err := s.resolveIDs(ctx, &after); err != nil {
			return nil, err
		}
		if w.anchor, err = s.anchor(ctx, after); err != nil {
			return nil, err
		}
	default:

		err = s.m.st.View(ctx, func(rd *store.Reader) error {
			es, err := s.candidates(rd, w, nil, label, true)
			if len(es) > 0 {
				c := es[0]
				w.anchor = &c
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	switch o.OtherAfter {
	case "":
	case ThreadNone:
		w.otherSet, w.otherHead = true, ThreadNone
	default:
		after := o.OtherAfter
		if err := s.resolveIDs(ctx, &after); err != nil {
			return nil, err
		}
		if w.other, err = s.anchor(ctx, after); err != nil {
			return nil, err
		}
		w.otherSet, w.otherHead = true, w.other.ID
	}
	if w.anchor != nil {
		w.head = w.anchor.ID
	} else {
		w.head = ThreadNone
	}
	return w, nil
}

func (s *Surface) viewMoved(es []Entry, w *threadWatch, label string) bool {
	for _, e := range es {
		if e.FromNode == s.m.ID && strings.HasPrefix(e.From, label+"@") {
			continue
		}
		if w.anchor == nil || entryBefore(*w.anchor, e) {
			return true
		}
	}
	return false
}
