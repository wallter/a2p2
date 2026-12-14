package node

// What an inbox read counts (D117): messages after one message, from named
// senders, opening with a status word, and a thread watched for a reply.
//
// Responsibility: decide which unread entries an InboxOpts lets through and
// whether a watched thread has a message it did not hold at the start.
// Interface: InboxOpts.After, From, First, Thread and ThreadAfter; InboxView.ThreadNew and ThreadHead.
// Invariants: a filter only narrows what is shown and what ends a wait; it
// never marks anything seen; an entry it rejects stays unread.
// Knobs: MaxInboxFilters and MaxInboxFilterBytes.

import (
	"context"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/store"
)

// Limits of the filters of one read.
const (
	// MaxInboxFilters is the most From and the most First values a read takes.
	MaxInboxFilters = 16
	// MaxInboxFilterBytes is the longest From or First value.
	MaxInboxFilterBytes = 256
)

// inboxFilter is InboxOpts' After, From and First, ready to apply.
type inboxFilter struct {
	after       *Entry // only the fields entryBefore compares
	from, first []string
}

func (f inboxFilter) none() bool { return f.after == nil && len(f.from) == 0 && len(f.first) == 0 }

// checkFilters refuses filters out of bounds.
func (o InboxOpts) checkFilters() error {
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

// filter resolves o.After, which must be a message held here.
func (s *Surface) filter(ctx context.Context, o InboxOpts) (inboxFilter, error) {
	f := inboxFilter{from: o.From, first: normalFirst(o.First)}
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
		a = &Entry{Created: f.Created, FromNode: h.Record.Author(), Seq: f.Seq, Record: id}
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

// match reports whether e counts. With From or First only messages do.
func (f inboxFilter) match(e Entry) bool {
	if f.after != nil && !entryBefore(*f.after, e) {
		return false
	}
	if len(f.from) == 0 && len(f.first) == 0 {
		return true
	}
	if e.Kind != EntryMessage {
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

// fromMatches: some name is the author's label, or label@machine with the
// machine part starting the author's node id, as --to names agents.
func fromMatches(e Entry, names []string) bool {
	label, _, _ := strings.Cut(e.From, "@")
	for _, n := range names {
		l, m, ok := strings.Cut(n, "@")
		if l != label {
			continue
		}
		if !ok || m != "" && strings.HasPrefix(e.FromNode, m) {
			return true
		}
	}
	return false
}

// narrow is es without what the filter rejects.
func (f inboxFilter) narrow(es []Entry) []Entry {
	if f.none() {
		return es
	}
	out := make([]Entry, 0, len(es))
	for _, e := range es {
		if f.match(e) {
			out = append(out, e)
		}
	}
	return out
}

// threadWatch is a thread watched for a message newer than anchor.
type threadWatch struct {
	id     string
	anchor *Entry
}

// watchThread reads the thread of o.Thread as it is now and fixes what
// "newer" is measured from: o.After, else o.ThreadAfter, else the newest
// message the thread holds now.
func (s *Surface) watchThread(ctx context.Context, agent string, o InboxOpts, f inboxFilter) (*threadWatch, error) {
	if o.Thread == "" {
		return nil, nil
	}
	id := o.Thread
	if err := s.resolveIDs(ctx, &id); err != nil {
		return nil, err
	}
	es, err := s.thread(ctx, agent, id)
	if err != nil {
		return nil, err
	}
	w := &threadWatch{id: id, anchor: f.after}
	if w.anchor == nil && o.ThreadAfter != "" {
		after := o.ThreadAfter
		if err := s.resolveIDs(ctx, &after); err != nil {
			return nil, err
		}
		if w.anchor, err = s.anchor(ctx, after); err != nil {
			return nil, err
		}
	}
	if w.anchor == nil {
		w.anchor = newest(es)
	}
	return w, nil
}

// newest is the last of es in inbox order, as an anchor; nil for none.
func newest(es []Entry) *Entry {
	var n *Entry
	for i := range es {
		if n == nil || entryBefore(*n, es[i]) {
			n = &es[i]
		}
	}
	return n
}

// threadMoved reports whether the thread holds a message that the agent did
// not write and that came after the watch's anchor, and the id of the
// thread's newest message.
func (s *Surface) threadMoved(ctx context.Context, agent, label string, w *threadWatch) (bool, string, error) {
	es, err := s.thread(ctx, agent, w.id)
	if err != nil {
		return false, "", err
	}
	head := ""
	if n := newest(es); n != nil {
		head = n.ID
	}
	for _, e := range es {
		if e.FromNode == s.m.ID && strings.HasPrefix(e.From, label+"@") {
			continue
		}
		if w.anchor == nil || entryBefore(*w.anchor, e) {
			return true, head, nil
		}
	}
	return false, head, nil
}
