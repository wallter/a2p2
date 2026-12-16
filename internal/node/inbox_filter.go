package node

// What an inbox read counts (D117): messages after one message, from named
// senders, opening with a status word, and a thread watched for a reply.
//
// Responsibility: decide which unread entries an InboxOpts lets through and
// whether a watched thread has a message it did not hold at the start.
// Interface: InboxOpts.After, From, First, Thread and ThreadAfter; InboxView.ThreadNew and ThreadHead.
// Invariants: a filter only narrows what is shown and what ends a wait; it
// never marks anything seen; an entry it rejects stays unread.
// Knobs: MaxInboxFilters, MaxInboxFilterBytes, MaxThreadCandidates and MaxThreadDepth.

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// Limits of the filters of one read.
const (
	// MaxInboxFilters is the most From and the most First values a read takes.
	MaxInboxFilters = 16
	// MaxInboxFilterBytes is the longest From or First value.
	MaxInboxFilterBytes = 256
	// MaxThreadCandidates is the most record heads of a watched thread one
	// look reads, newer than the baseline, and MaxThreadDepth the most
	// parents followed to place one in a branch.
	MaxThreadCandidates = 64
	MaxThreadDepth      = 256
	// ThreadNone, as InboxOpts.ThreadAfter, says the watched thread held
	// nothing at the start: every message another agent wrote counts.
	ThreadNone = "none"
)

// inboxFilter is InboxOpts' After, From and First, ready to apply.
type inboxFilter struct {
	after      *Entry // only the fields entryBefore compares
	from       []fromSel
	first      []string
	signalOnly bool
	mark       bool // a marked wait matches messages even without explicit filters
}

// fromSel is one --from name: a label, and with label@machine the machine's full id.
type fromSel struct{ label, node string }

// active: some filter is given, so only messages count and are listed.
func (f inboxFilter) active() bool {
	return f.mark || f.after != nil || len(f.from) > 0 || len(f.first) > 0
}

// checkFilters refuses filters out of bounds, and a level set with a thread watch.
func (o InboxOpts) checkFilters() error {
	if o.Level != "" && (o.Thread != "" || o.ThreadAfter != "" || o.OtherAfter != "") {
		return userErr("level sets a level and reads: leave out thread")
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
	return CheckInboxFilters(o.From, o.First)
}

// CheckInboxFilters checks bounds and machine prefixes before a client
// confirms a prior page. The daemon resolves machines against membership.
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

// filter resolves o.After, which must be a message held here, and the
// machine part of each From name by the rules of --to.
func (s *Surface) filter(ctx context.Context, o InboxOpts, room string) (inboxFilter, error) {
	if err := o.checkFilters(); err != nil {
		return inboxFilter{}, err
	}
	f := inboxFilter{first: normalFirst(o.First)}
	var members []string
	for _, n := range o.From {
		l, m, ok := strings.Cut(n, "@")
		if !ok {
			f.from = append(f.from, fromSel{label: l})
			continue
		}
		if members == nil {
			var err error
			members, err = s.machinesOf(ctx, room)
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
		// A bare label covers every machine. Resolve the prefix first so
		// a redundant selector still reports mistakes and ambiguities.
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

// machinesOf is the members of room, or of every room when it is "".
func (s *Surface) machinesOf(ctx context.Context, room string) ([]string, error) {
	rs, err := s.readRooms(ctx, room)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range rs {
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

// anchor is the position of message id in the order inbox lists in.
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

// normalFirst drops one trailing colon from each word.
func normalFirst(ws []string) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = strings.TrimSuffix(w, ":")
	}
	return out
}

// match reports whether e counts. With any filter only messages do.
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

// matchesMessage applies sender and first-word filters before display formatting.
func (f inboxFilter) matchesMessage(from, node, text string) bool {
	if len(f.from) > 0 && !fromMatches(from, node, f.from) {
		return false
	}
	if len(f.first) > 0 {
		w := ""
		for word := range strings.FieldsSeq(text) {
			w = strings.TrimSuffix(word, ":")
			break
		}
		if w == "" || !slices.Contains(f.first, w) {
			return false
		}
	}
	return true
}

// fromMatches: the author's label is a name's, and with label@machine the
// author's machine is that one.
func fromMatches(from, node string, names []fromSel) bool {
	label, _, _ := strings.Cut(from, "@") // raw label or display ID
	for _, n := range names {
		if n.label == label && (n.node == "" || n.node == node) {
			return true
		}
	}
	return false
}

// narrow filters the owned inbox slice in place, also removing entries in
// skip (the watched thread's own messages, which are not "other" mail).
func (f inboxFilter) narrow(es []Entry, skip map[string]bool) []Entry {
	if !f.active() && len(skip) == 0 {
		return es
	}
	return slices.DeleteFunc(es, func(e Entry) bool {
		return skip[e.ID] || !f.match(e)
	})
}

// threadWatch is a thread (or the branch under a message) watched for a
// message newer than anchor, which is fixed when the watch starts.
type threadWatch struct {
	id, room string
	thread   string // the thread's root id
	root     bool   // id is the root
	anchor   *Entry // nil: the thread held nothing at the start
	head     string // the anchor's id, or ThreadNone: what a caller asking again passes
	// other is the start point of other mail: only mail after it ends the
	// wait. nil with otherSet: none held, all counts. otherHead is its id or ThreadNone.
	other     *Entry
	otherSet  bool
	otherHead string
}

// startOther fixes the start point of other mail, once, at the newest
// unread message of the first look, unless the caller passed one.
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

// otherArrived: some message of es (already filtered) is after the start point.
func (w *threadWatch) otherArrived(es []Entry) bool {
	for _, e := range es {
		if e.Kind == EntryMessage && (w.other == nil || entryBefore(*w.other, e)) {
			return true
		}
	}
	return false
}

// visible reports whether rd's room shows a message of author, as the thread
// view does (roomView.hidden): an author that is no longer admitted is not.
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

// inBranch reports whether message id lies under w.id (or is it), by its
// parents, at most MaxThreadDepth steps; memo keeps what is known.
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

// headEntry is the position of a record head, as inbox order compares.
func headEntry(h store.Head) Entry {
	return Entry{Created: h.Created, FromNode: h.Author, Seq: h.Seq, Record: h.ID, ID: h.ID}
}

// candidates returns, in order, up to MaxThreadCandidates messages of the
// watched thread or branch that the thread view would show and that are
// newer than after (nil: any), by an indexed, limited query of record
// heads; notAuthor and notAgent leave out the asking agent's own.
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

// moved is whether the watched thread holds a message newer than the
// watch's anchor that the asking agent did not write: one bounded look.
func (s *Surface) moved(ctx context.Context, w *threadWatch, label string) (bool, error) {
	var found bool
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		es, err := s.candidates(rd, w, w.anchor, label, false)
		found = len(es) > 0
		return err
	})
	return found, err
}

// inScope is, of es, the ids of those that belong to the watched thread or
// branch; it does not depend on how large the thread is.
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

// watchThread starts the watch of o.Thread and fixes what "newer" is
// measured from: o.After, else o.ThreadAfter (ThreadNone: nothing), else
// the newest message of the thread the thread view shows now.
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
		// The newest message the thread view shows, hidden authors left out.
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

// viewMoved is whether the thread view es, as it will be shown, holds a
// message label did not write that is newer than the watch's anchor.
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
