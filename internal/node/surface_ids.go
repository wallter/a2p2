package node

// How the surfaces write who wrote a message and which room it is in, so
// that a model or a person cannot take another machine's mail for this
// machine's (decision D65):
//
//   - Here on every entry says whether its author is this machine,
//     compared by the full machine key, never by the short id.
//   - A machine whose short id (8 hex characters, 32 bits) another known
//     machine shares is written with its full key, in entries, writers,
//     status and the person's id, and marked (IDShared).
//   - Only the local room is shown as "local". Another room whose label
//     reads as "local", or as another held room's label, is shown with
//     "#" and the start of its id.

import (
	"context"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// idForms says how machine ids are written: shared holds every full key
// whose short id another key known here shares.
type idForms struct {
	shared map[string]bool
}

// node is machine key n as shown: its short id, or the full key when
// another known machine shares that short id.
func (x idForms) node(n string) string {
	if x.shared[n] {
		return n
	}
	return short(n)
}

// agent is the agent id of label on machine n as shown.
func (x idForms) agent(label, n string) string { return label + "@" + x.node(n) }

// sharedShort keeps one full key per prefix. Only a second distinct
// key needs an entry in the result, along with the original key.
func sharedShort(self string, extra []string, rooms ...[]string) map[string]bool {
	// The largest room is a lower bound on distinct members. Summing
	// all rooms or counting repeated correspondents can overallocate.
	size := 0
	for _, members := range rooms {
		size = max(size, len(members))
	}
	first := make(map[string]string, size)
	first[short(self)] = self
	var shared map[string]bool
	add := func(keys []string) {
		for _, k := range keys {
			if k == "" {
				continue
			}
			prefix := short(k)
			other := first[prefix]
			if other == "" {
				first[prefix] = k
			} else if other != k {
				if shared == nil {
					shared = make(map[string]bool)
				}
				shared[other], shared[k] = true, true
			}
		}
	}
	add(extra)
	for _, members := range rooms {
		add(members)
	}
	return shared
}

// ids compares this machine, the current members and extra correspondents
// such as former writers. Displaying keys needs no room labels or SQL.
func (s *Surface) ids(ctx context.Context, extra []string) (idForms, error) {
	if err := ctx.Err(); err != nil {
		return idForms{}, err
	}
	x, _ := s.r.displayIDs(nil, extra)
	return x, nil
}

// displayIDs takes one snapshot of published memberships. Filter the
// caller's private room list in place for Identity. Even a room published
// after that list was read can make a short machine ID ambiguous.
func (r *Rooms) displayIDs(rooms []store.LogRoom, extra []string) (idForms, []store.LogRoom) {
	r.smu.Lock()
	held := rooms[:0]
	for _, room := range rooms {
		if _, ok := r.states[room.ID]; ok {
			held = append(held, room)
		}
	}
	// State publishes immutable member slices. Copy only their headers
	// under the lock and compare the keys after releasing it.
	groups := make([][]string, 0, len(r.states))
	for _, st := range r.states {
		groups = append(groups, st.Members)
	}
	r.smu.Unlock()
	return idForms{shared: sharedShort(r.m.ID, extra, groups...)}, held
}

// fromLabel is the agent label of an entry's author.
func fromLabel(e Entry) string {
	l, _, _ := strings.Cut(e.From, "@")
	return l
}

// Writer is the agent id, written like From, of whoever wrote what the
// entry shows: ChangedBy when another agent of the author's machine wrote
// the replacement shown or the notice's change, else From. Summaries
// that name one sender per entry (unread, the hook) name the writer, so
// they never give one agent's text under another's label (D65).
func (e Entry) Writer() string {
	if e.ChangedBy != "" {
		return e.ChangedBy
	}
	return e.From
}

// ChangedWords are the words the CLI and alerts write for an entry's
// ChangedBy: "changed by" and the agent, and, when it is labelled human,
// its mark (AuthorMark). The editor is an agent of the author's machine,
// so here is the author's (Entry.Here). "" when changedBy is.
func ChangedWords(changedBy string, here bool) string {
	if changedBy == "" {
		return ""
	}
	w := "changed by " + EscapeDisplay(changedBy)
	if l, _, _ := strings.Cut(changedBy, "@"); IsPerson(l) {
		w += ", " + AuthorMark(changedBy, here)
	}
	return w
}

// marked fills in, on each entry, whether this machine wrote it (Here,
// from the full key) and the ids of its author and addressees as shown:
// a short id another known machine shares is written in full and the
// entry marked IDShared.
func (s *Surface) marked(ctx context.Context, es []Entry) ([]Entry, error) {
	if len(es) == 0 {
		return es, nil
	}
	x, err := s.ids(ctx, entryNodes(es))
	if err != nil {
		return es, err
	}
	return s.markWith(x, es), nil
}

// Even an off-page correspondent can make a displayed short ID ambiguous.
// Keep those keys when an inbox or history scan discards entries.
func (e *Entry) addNodes(nodes map[string]bool) {
	nodes[e.FromNode] = true
	for _, a := range e.To {
		nodes[a.Node] = true
	}
}

// entryNodes collects all author and addressee keys without flattening
// a multi-room inbox into a second copy of every entry.
func entryNodes(groups ...[]Entry) []string {
	var out []string
	for _, es := range groups {
		for i := range es {
			out = append(out, es[i].FromNode)
			for _, a := range es[i].To {
				out = append(out, a.Node)
			}
		}
	}
	return out
}

// markWith is marked with the ids as shown x, from one snapshot of the
// memberships held.
func (s *Surface) markWith(x idForms, es []Entry) []Entry {
	for i := range es {
		e := &es[i]
		e.Here = e.FromNode == s.m.ID
		if x.shared[e.FromNode] {
			e.From, e.IDShared = x.agent(fromLabel(*e), e.FromNode), true
			if l, _, ok := strings.Cut(e.ChangedBy, "@"); ok {
				e.ChangedBy = x.agent(l, e.FromNode)
			}
		}
		for _, a := range e.To {
			if x.shared[a.Node] {
				e.IDShared = true
			}
		}
		if e.IDShared && len(e.To) > 0 {
			e.ToIDs = make([]string, len(e.To))
			for k, a := range e.To {
				e.ToIDs[k] = x.agent(a.Agent, a.Node)
			}
		}
	}
	return es
}

// SharedIDs is every machine key known here (this machine and the
// members of every room held) whose short id another one shares: the
// keys written in full.
func (s *Surface) SharedIDs(ctx context.Context) (map[string]bool, error) {
	x, err := s.ids(ctx, nil)
	return x.shared, err
}

// IsPerson reports whether label is the reserved label of a machine's
// person, in any case: the label a person's answer comes under. Only
// human on this machine is this machine's person (Entry.Here).
func IsPerson(label string) bool { return strings.EqualFold(label, HumanLabel) }

// The words the CLI and alerts write after an author for where it is,
// decided by AuthorMark; the page draws the same ones (app.js,
// authorMarks) and MCP gives person and from_this_machine fields.
const (
	MarkOtherPerson = "another machine's person, not you"
	MarkThisPerson  = "this machine's person"
	MarkNotPerson   = "this machine, not its person"
	MarkThisMachine = "this machine"
)

// AuthorMark is the mark of an author written as agent id from, with
// here from the full machine key (Entry.Here): "" for an agent of
// another machine. Any member machine can post as human, so human on
// another machine is never this machine's person, and only exactly
// human written here is. Agent labels are checked on receipt and hold
// no space or bracket, so a label cannot write a mark itself.
func AuthorMark(from string, here bool) string {
	if from == "" {
		return ""
	}
	l, _, _ := strings.Cut(from, "@")
	switch person := IsPerson(l); {
	case person && !here:
		return MarkOtherPerson
	case person && l == HumanLabel:
		return MarkThisPerson
	case person:
		return MarkNotPerson
	case here:
		return MarkThisMachine
	}
	return ""
}

// ---- room labels as shown ----

// roomTag is the part of a room id shown after "#" when two rooms read
// alike: the first 8 hex characters.
func roomTag(id string) string {
	h := strings.TrimPrefix(id, "r_")
	if len(h) > 8 {
		return h[:8]
	}
	return h
}

// ShownLabels is the label each room is shown with to an agent, from
// stored labels by room id; local is the local room's id. The local room
// is "local". Any other room whose label reads as "local", as another
// room's label or as another room's id (LabelKey) gets "#" and the start
// of its id; if that still reads alike, "#" and the whole id; if even
// that does, the bare room id. Each step is taken again until no two
// rooms read alike, so the result is unique: room ids are. The page and
// the CLI draw rooms that read alike their own way.
func ShownLabels(local string, stored map[string]string) map[string]string {
	step := make(map[string]int, len(stored)) // 0 as stored, 1 tag, 2 whole id, 3 bare id
	shownAt := func(id string) string {
		switch step[id] {
		case 0:
			return stored[id]
		case 1:
			return stored[id] + "#" + roomTag(id)
		case 2:
			return stored[id] + "#" + strings.TrimPrefix(id, "r_")
		}
		return id
	}
	out := make(map[string]string, len(stored))
	idKey := make(map[string]string, len(stored))
	for id := range stored {
		idKey[LabelKey(id)] = id
	}
	lk := LabelKey(LocalLabel)
	for {
		for id := range stored {
			out[id] = shownAt(id)
		}
		if _, ok := stored[local]; ok {
			out[local] = LocalLabel
		}
		by := map[string][]string{}
		for id, l := range out {
			by[LabelKey(l)] = append(by[LabelKey(l)], id)
		}
		again := false
		up := func(id string) {
			if id != local && step[id] < 3 {
				step[id]++
				again = true
			}
		}
		for k, ids := range by {
			if len(ids) > 1 {
				for _, id := range ids {
					up(id)
				}
				continue
			}
			if id := ids[0]; (k == lk && id != local) || (idKey[k] != "" && idKey[k] != id) {
				up(id)
			}
		}
		if !again {
			return out
		}
	}
}

// shownLabels is ShownLabels of the rooms rs.
func (s *Surface) shownLabels(rs []store.LogRoom) map[string]string {
	stored := make(map[string]string, len(rs))
	for _, r := range rs {
		stored[r.ID] = r.Label
	}
	return ShownLabels(s.local, stored)
}

// reservedLocal reports whether label reads as the local room's label.
func reservedLocal(label string) bool { return LabelKey(label) == LabelKey(LocalLabel) }

// AgentIDs are the agent ids of to as shown now: a short id another
// known machine shares is written in full. It never fails: if the
// memberships cannot be read, the ids are written with short ids, so a
// send that committed is never reported as failed.
func (s *Surface) AgentIDs(ctx context.Context, to []core.Addressee) []string {
	var extra []string
	for _, a := range to {
		extra = append(extra, a.Node)
	}
	x, _ := s.ids(ctx, extra)
	out := make([]string, 0, len(to))
	for _, a := range to {
		out = append(out, x.agent(a.Agent, a.Node))
	}
	return out
}
