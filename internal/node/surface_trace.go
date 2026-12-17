package node

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type TraceView struct {
	ID   string
	Room string

	Saved  bool
	Reason string

	From     string
	FromNode string
	Here     bool
	IDShared bool

	ConflictingIDs []string
	Copies         []CopyView
	Handled        []HandledView

	To []RecipientView

	Files []TraceFile
}

type RecipientView struct {
	Agent    string
	Node     string
	Here     bool
	IDShared bool
	Known    bool
	Read     bool
	EditRead *bool
}

type CopyView struct {
	Node     string
	At       time.Time
	Member   bool
	IDShared bool
}

type HandledView struct {
	Agent    string
	Node     string
	Here     bool
	IDShared bool
	At       time.Time
}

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

		hasFiles := x.f.Files != ""
		for _, h := range hs {
			hasFiles = hasFiles || h.f.Files != ""
			if h.f.Kind == core.KindHandled && h.effect == store.EffectOK {
				t.Handled = append(t.Handled, HandledView{Agent: h.f.Agent, Node: h.author, At: h.f.Created})
				handlers = append(handlers, h.author)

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

		cs, err = v.rd.Copies(room, author, epoch, seq)
		return err
	})
	if err != nil {
		return TraceView{}, err
	}

	keys := append(handlers, author)
	for _, r := range t.To {
		keys = append(keys, r.Node)
	}
	for _, c := range cs {
		keys = append(keys, c.Peer)
	}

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
