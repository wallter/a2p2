package node

// Trace: which machines hold a copy of a message, and who handled it.

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// TraceView is what is known here of one message (A4).
type TraceView struct {
	ID   string
	Room string
	// Saved: this machine holds the message's signed header. Whether it
	// holds the text is Reason.
	Saved  bool
	Reason string // its text here: live, expired, withdrawn, not_admitted or missing
	// From is the message's author as entries write it (the full key when
	// its short id is shared), FromNode its key; Here and IDShared as in
	// Entry, from the full key.
	From     string
	FromNode string
	Here     bool
	IDShared bool
	// ConflictingIDs are refused records at this message's exact position.
	// Copy reports cannot distinguish these records from the held one.
	ConflictingIDs []string
	Copies         []CopyView
	Handled        []HandledView
	// To are the message's addressees, as signed. Nothing about another
	// machine's agent is known here beyond the address.
	To []RecipientView
	// Files are the files of the winning version, with holders' answers.
	Files []TraceFile
}

// RecipientView is one addressee of a traced message. Known and Read are
// only for an agent of this machine (Here): whether its label is
// registered here, and whether the daemon has the agent's Seen (or its
// handled report) for the message. An agent of another machine has no
// read state here, and none is ever sent across machines.
type RecipientView struct {
	Agent    string // as entries write it: label@short id
	Node     string
	Here     bool
	IDShared bool
	Known    bool
	Read     bool
	EditRead *bool // only for a registered local recipient and a live edit
}

// CopyView is a machine that showed this one it holds the author's stream
// up to the message's position. That is position evidence only: it does
// not tell apart another record the author signed at the same position.
type CopyView struct {
	Node     string
	At       time.Time // when this machine observed it, not when the copy was made
	Member   bool      // a member of the room now, in this machine's view (not then)
	IDShared bool      // Node's short id is another known machine's too
}

// HandledView is a handling report held here: Agent is its writer as
// entries write it (the full key when the short id is shared), Node the
// writer's machine key, Here and IDShared as in Entry.
type HandledView struct {
	Agent    string
	Node     string
	Here     bool
	IDShared bool
	At       time.Time // when the report was written, as its author signed it
}

// Trace shows where message id got to: saved here, the reason its text is
// or is not here, the copies other machines reported (dated observations)
// and the handling reports held. An id not held here is an error.
func (s *Surface) Trace(ctx context.Context, id string) (TraceView, error) {
	if err := s.resolveIDs(ctx, &id); err != nil {
		return TraceView{}, err
	}
	room, err := s.roomOf(ctx, id)
	if errors.Is(err, ErrNotHeld) {
		return TraceView{}, codedErr(ErrorNotFound, "no message %q is held on this machine", id)
	}
	if err != nil {
		return TraceView{}, err
	}
	st, err := s.r.State(room)
	if err != nil {
		return TraceView{}, err
	}
	t := TraceView{ID: id, Room: room, Saved: true}
	var author, label string
	var cs []store.Copy
	var handlers []string
	// A trace follows IDs, never stream positions. Apply the membership
	// filter without loading the first record of every stream in the room.
	err = s.m.viewWith(ctx, room, (*roomView).loadMembers, func(v *roomView) error {
		var x *rec
		err := v.rd.ReadTraceRecord(room, id, func(h store.ReadRecord, referenced bool) {
			x = v.cacheMessage(h, referenced)
		})
		if err != nil {
			return err
		}
		if x == nil || v.hidden(x.author) {
			return ErrNotHeld
		}
		if x.f.Kind != core.KindMessage {
			return userErr("%s is not a message", id)
		}
		t.Reason, author, label = x.reason, x.author, x.f.Agent
		epoch, seq := x.f.Epoch, x.f.Seq
		forks, err := v.rd.Forks(room, author, epoch, seq)
		if err != nil {
			return err
		}
		for _, fork := range forks {
			t.ConflictingIDs = append(t.ConflictingIDs, fork.ID)
		}
		// A live original can have a missing or expired edit. Match the
		// inbox without overriding withdrawal or history restrictions.
		var edit string
		if x.reason == store.ReasonLive {
			_, ver, wait, err := v.currentText(x)
			if err != nil {
				return err
			}
			t.Reason = ver.reason
			if wait != nil {
				t.Reason = store.ReasonMissing
			} else if ver.reason == store.ReasonLive && ver.id != id {
				edit = ver.id
			}
		}
		var local []string
		for _, a := range x.f.To {
			if a.Node == v.self {
				local = append(local, a.Agent)
			}
		}
		reads, err := v.rd.RecipientReads(room, id, expiredMark+id, edit, local)
		if err != nil {
			return err
		}
		hs, err := v.refs(id)
		if err != nil {
			return err
		}
		// Only messages and replacements can name a manifest. Use the
		// headers we already have to skip file resolution for text.
		hasFiles := x.f.Files != ""
		for _, h := range hs {
			hasFiles = hasFiles || h.f.Files != ""
			if h.f.Kind == core.KindHandled && h.effect == store.EffectOK {
				t.Handled = append(t.Handled, HandledView{Agent: h.f.Agent, Node: h.author, At: h.f.Created})
				handlers = append(handlers, h.author)
				// A local handling report also confirms a registered recipient.
				if r, known := reads[h.f.Agent]; known && h.author == v.self {
					r.Read = true
					reads[h.f.Agent] = r
				}
			}
		}
		for _, a := range x.f.To {
			rv := RecipientView{Agent: a.Agent, Node: a.Node, Here: a.Node == v.self}
			if rv.Here {
				if r, known := reads[a.Agent]; known {
					rv.Read, rv.Known = r.Read || r.EditRead, true
					if edit != "" {
						rv.EditRead = &r.EditRead
					}
				}
			}
			t.To = append(t.To, rv)
		}
		if hasFiles {
			t.Files, err = v.traceFiles(id)
			if err != nil {
				return err
			}
		}
		// Compare copy reports and any conflicting IDs in one snapshot.
		cs, err = v.rd.Copies(room, author, epoch, seq)
		return err
	})
	if err != nil {
		return TraceView{}, err
	}
	// The author, each handler and each copy's machine are written as
	// entries write them, and marked from the full key (D65).
	keys := append(handlers, author)
	for _, r := range t.To {
		keys = append(keys, r.Node)
	}
	for _, c := range cs {
		keys = append(keys, c.Peer)
	}
	// Observations may name former members no longer in any room.
	for _, f := range t.Files {
		for _, h := range f.Holders {
			keys = append(keys, h.Node)
		}
	}
	x, err := s.ids(ctx, keys)
	if err != nil {
		return TraceView{}, err
	}
	t.From, t.FromNode, t.Here, t.IDShared = x.agent(label, author), author, author == s.m.ID, x.shared[author]
	for i := range t.To {
		r := &t.To[i]
		r.Agent, r.IDShared = x.agent(r.Agent, r.Node), x.shared[r.Node]
	}
	for i := range t.Handled {
		h := &t.Handled[i]
		h.Agent, h.Here, h.IDShared = x.agent(h.Agent, h.Node), h.Node == s.m.ID, x.shared[h.Node]
	}
	for _, c := range cs {
		t.Copies = append(t.Copies, CopyView{Node: c.Peer, At: c.At, Member: slices.Contains(st.Members, c.Peer), IDShared: x.shared[c.Peer]})
	}
	for _, f := range t.Files {
		x.markHolders(f.Holders)
	}
	return t, nil
}
