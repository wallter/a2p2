package node

import (
	"context"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// NewMail is the unread mail that no inbox read has shown an agent yet: how
// much, and who wrote the newest.
type NewMail struct {
	Count int
	From  string // an agent id as every view shows it; empty when Count is 0
}

// NewMail counts it over every room, for the answer to a send. What the agent
// has been shown and is still to confirm is no news, nor is the message with
// the ID except, which it is answering. The person has a page for this and
// gets none. A failure costs the note, never the send, so it is none too.
func (s *Surface) NewMail(ctx context.Context, agent, except string) NewMail {
	label, err := s.label(agent)
	if err != nil || IsPerson(label) {
		return NewMail{}
	}
	if except != "" && s.resolveIDs(ctx, &except) != nil {
		return NewMail{}
	}
	rs, err := s.rooms(ctx, "")
	if err != nil {
		return NewMail{}
	}
	var out NewMail
	var newest *rec
	for _, r := range rs {
		err := s.m.readView(ctx, r.ID, func(v *roomView) error {
			g, err := v.inboxAgent(label, "", (*roomView).loadMembers)
			if err != nil {
				return err
			}
			shown := g.receipts
			if shown == nil {
				if shown, err = v.rd.Receipts(label, r.ID); err != nil {
					return err
				}
			}
			_, _, err = v.walk(g, label, func(i inboxItem) error {
				read := i.read()
				if version, ok := shown[i.key]; ok && version == read.Version || read.Msg == except {
					return nil
				}
				out.Count++
				if newest == nil || i.h.f.Created.After(newest.f.Created) {
					newest = i.h
				}
				return nil
			})
			return err
		})
		if err != nil {
			return NewMail{}
		}
	}
	if newest != nil {
		out.From = s.AgentIDs(ctx, []core.Addressee{{Node: newest.author, Agent: newest.f.Agent}})[0]
	}
	return out
}

// threadAddressees visits whom the messages of a thread name, the newest
// message first.
func threadAddressees(rd *store.Reader, room, root string, visit func(core.Addressee)) error {
	var to [][]core.Addressee
	err := rd.ReadThread(room, root, func(r store.ReadRecord, _ bool) {
		if len(r.Fields.To) > 0 && r.Reason != store.ReasonNotAdmitted {
			to = append(to, r.Fields.To)
		}
	})
	for i := len(to) - 1; i >= 0; i-- {
		for _, a := range to[i] {
			visit(a)
		}
	}
	return err
}
