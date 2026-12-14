package node

// What an inbox read counts (D117): messages after one message, from named
// senders, opening with a status word, and a thread watched for a reply.
//
// Responsibility: decide which unread entries an InboxOpts lets through and
// whether a watched thread has a message it did not hold at the start.
// Interface: InboxOpts.After, From, First, Thread and ThreadAfter; InboxView.ThreadNew and ThreadHead.
// Invariants: a filter only narrows what is shown and what ends a wait; it
// never marks anything seen; an entry it rejects stays unread.
// Knobs: MaxInboxFilters, MaxInboxFilterBytes and MaxThreadScan.

import (
	"context"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Limits of the filters of one read.
const (
	// MaxInboxFilters is the most From and the most First values a read takes.
	MaxInboxFilters = 16
	// MaxInboxFilterBytes is the longest From or First value.
	MaxInboxFilterBytes = 256
	// MaxThreadScan is the most records of a watched thread one look reads.
	MaxThreadScan = 4096
	// ThreadNone, as InboxOpts.ThreadAfter, says the watched thread held
	// nothing at the start: every message another agent wrote counts.
	ThreadNone = "none"
)

// inboxFilter is InboxOpts' After, From and First, ready to apply.
type inboxFilter struct {
	after *Entry // only the fields entryBefore compares
	from  []fromSel
	first []string
}

// fromSel is one --from name: a label, and with label@machine the machine's full id.
type fromSel struct{ label, node string }

// active: some filter is given, so only messages count and are listed.
func (f inboxFilter) active() bool { return f.after != nil || len(f.from) > 0 || len(f.first) > 0 }

// checkFilters refuses filters out of bounds, and a level set with a thread watch.
func (o InboxOpts) checkFilters() error {
	if o.Level != "" && (o.Thread != "" || o.ThreadAfter != "") {
		return userErr("level sets a level and reads: leave out thread")
	}
	for name, vs := range map[string][]string{"from": o.From, "first": o.First} {
		if len(vs) > MaxInboxFilters {
			return userErr("%s takes at most %d values", name, MaxInboxFilters)
		}
		for _, v := range vs {
			if v == "" || len(v) > MaxInboxFilterBytes {
				return userErr("each %s value is 1 to %d bytes", name, MaxInboxFilterBytes)
			}
		}
	}
	return nil
}

// filter resolves o.After, which must be a message held here, and the
// machine part of each From name by the rules of --to.
func (s *Surface) filter(ctx context.Context, o InboxOpts, room string) (inboxFilter, error) {
	f := inboxFilter{first: normalFirst(o.First)}
	if len(o.From) > 0 {
		members, err := s.machinesOf(room)
		if err != nil {
			return f, err
		}
		for _, n := range o.From {
			l, m, ok := strings.Cut(n, "@")
			if !ok {
				f.from = append(f.from, fromSel{label: l})
				continue
			}
			if len(m) < minMachinePrefix {
				return f, userErr("%q: the machine part is at least %d characters of an id a2p2 status lists", n, minMachinePrefix)
			}
			got := machinesWithPrefix(members, m)
			switch {
			case len(got) > 1:
				return f, ambiguousMachine(n, len(got))
			case len(got) == 0:
				return f, userErr("%q names no machine of your rooms; write label@ID with one of its machines", n)
			}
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
func (s *Surface) machinesOf(room string) ([]string, error) {
	var ids []string
	if room != "" {
		ids = []string{room}
	} else {
		rs, err := s.rooms(context.Background())
		if err != nil {
			return nil, err
		}
		for _, r := range rs {
			ids = append(ids, r.ID)
		}
	}
	var out []string
	for _, id := range ids {
		st, err := s.r.State(id)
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
	if len(f.from) > 0 && !fromMatches(e, f.from) {
		return false
	}
	if len(f.first) > 0 {
		w := ""
		if fs := strings.Fields(e.Text); len(fs) > 0 {
			w = strings.TrimSuffix(fs[0], ":")
		}
		if w == "" || !slices.Contains(f.first, w) {
			return false
		}
	}
	return true
}

// fromMatches: the author's label is a name's, and with label@machine the
// author's machine is that one.
func fromMatches(e Entry, names []fromSel) bool {
	label, _, _ := strings.Cut(e.From, "@")
	for _, n := range names {
		if n.label == label && (n.node == "" || n.node == e.FromNode) {
			return true
		}
	}
	return false
}

// narrow is es without what the filter rejects, and without the entries in
// skip (the watched thread's own messages, which are not "other" mail).
func (f inboxFilter) narrow(es []Entry, skip map[string]bool) []Entry {
	if !f.active() && len(skip) == 0 {
		return es
	}
	out := make([]Entry, 0, len(es))
	for _, e := range es {
		if !skip[e.ID] && f.match(e) {
			out = append(out, e)
		}
	}
	return out
}

// threadWatch is a thread (or the branch under a message) watched for a
// message newer than anchor, which is fixed when the watch starts.
type threadWatch struct {
	id, room string
	root     bool
	anchor   *Entry // nil: the thread held nothing at the start
	head     string // the anchor's id, or ThreadNone: what a caller asking again passes
}

// threadScan is what one bounded look at the watched thread found, from
// the record headers only: no entry is built.
type threadScan struct {
	ids   map[string]bool
	moved bool
	last  *Entry
}

// scan reads the headers of the watched thread's messages (at most
// MaxThreadScan) and tells whether one is newer than the anchor and not
// written by label here.
func (s *Surface) scan(ctx context.Context, w *threadWatch, label string) (threadScan, error) {
	sc := threadScan{ids: map[string]bool{}}
	note := func(h store.Held) {
		f := h.Record.Fields()
		id := h.Record.ID()
		if f.Kind != core.KindMessage || sc.ids[id] {
			return
		}
		sc.ids[id] = true
		e := Entry{Created: f.Created, FromNode: h.Record.Author(), Seq: f.Seq, Record: id, ID: id}
		if sc.last == nil || entryBefore(*sc.last, e) {
			c := e
			sc.last = &c
		}
		own := h.Record.Author() == s.m.ID && f.Agent == label
		if !own && (w.anchor == nil || entryBefore(*w.anchor, e)) {
			sc.moved = true
		}
	}
	err := s.m.st.View(ctx, func(rd *store.Reader) error {
		if w.root {
			hs, err := rd.ByThread(w.room, w.id)
			for _, h := range hs[:min(len(hs), MaxThreadScan)] {
				note(h)
			}
			return err
		}
		queue, seen := []string{w.id}, map[string]bool{}
		for len(queue) > 0 && len(seen) < MaxThreadScan {
			id := queue[0]
			queue = queue[1:]
			if seen[id] {
				continue
			}
			seen[id] = true
			if h, ok, err := rd.Record(w.room, id); err != nil {
				return err
			} else if ok {
				note(h)
			}
			kids, err := rd.ByParent(w.room, id)
			if err != nil {
				return err
			}
			for _, k := range kids {
				queue = append(queue, k.Record.ID())
			}
		}
		return nil
	})
	return sc, err
}

// watchThread starts the watch of o.Thread and fixes what "newer" is
// measured from: o.After, else o.ThreadAfter (ThreadNone: nothing), else
// the newest message the thread holds now.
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
	w := &threadWatch{id: id, room: room}
	err = s.m.st.View(ctx, func(rd *store.Reader) error {
		h, ok, err := rd.Record(room, id)
		if err == nil && !ok {
			err = ErrNotHeld
		}
		if err == nil {
			w.root = h.Record.Fields().Thread == ""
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
		sc, err := s.scan(ctx, w, label)
		if err != nil {
			return nil, err
		}
		w.anchor = sc.last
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
