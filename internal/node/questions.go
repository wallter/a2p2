// Questions to the person of this machine. One has choices or came by
// ask_human, and names the person. It stays unread, so it stays on every list,
// until the person answers it or reports it handled, or until it is withdrawn or
// its text expires. Reading it only keeps a2p2 inbox from printing it again.

package node

import (
	"context"
	"slices"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// AskRef starts the client reference of a send by ask_human. The signed record
// has no room for that word, and only the machine that asked needs it.
const AskRef = "ask:"

// Asks reports whether a message to the person asks for an answer.
func Asks(e Entry) bool { return len(e.Choices) > 0 || e.Asked }

// question reports whether the item asks the person by ask_human, and whether
// it is a question that stays open when it is read.
func (v *roomView) question(i inboxItem) (asked, open bool, err error) {
	msg := i.h
	if msg.f.Kind != core.KindMessage {
		if msg, err = v.get(msg.f.Ref); err != nil {
			return false, false, err
		}
	}
	if msg == nil || i.kind != EntryMessage && i.kind != EntryReplaced ||
		!slices.Contains(msg.f.To, core.Addressee{Node: v.self, Agent: HumanLabel}) {
		return false, false, nil
	}
	if msg.author == v.self {
		if asked, err = v.rd.SentUnder(msg.f.Agent, AskRef, msg.id); err != nil {
			return false, false, err
		}
	}
	return asked, asked || len(msg.f.Choices) > 0, nil
}

// printedBefore reports whether an inbox read gave the person this version.
func (v *roomView) printedBefore(g *agentState, e Entry) (bool, error) {
	if g.printed == nil {
		var err error
		if g.printed, err = v.rd.HowShown(g.agent, v.room); err != nil {
			return false, err
		}
	}
	r := g.printed[e.Key]
	return r.Version == e.Version && r.How == store.ShownPrinted, nil
}

// printed keeps in mind which questions the person has read, so that the next
// inbox read counts them and prints only what is new.
func (s *Surface) printed(ctx context.Context, label string, res []SeenResult) error {
	var reads []store.Read
	for _, r := range res {
		if r.Reason == SeenWaits {
			reads = append(reads, store.Read{Key: r.Key, Version: r.Version})
		}
	}
	if len(reads) == 0 {
		return nil
	}
	return s.m.st.Printed(ctx, label, "", reads)
}

// Questions lists what waits for the person: the questions, and unread messages
// that name the person.
func (s *Surface) Questions(ctx context.Context) ([]Entry, error) {
	rs, err := s.readRooms(ctx, "")
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, r := range rs {
		v, err := s.m.Inbox(ctx, r.ID, HumanLabel)
		if err != nil {
			return nil, err
		}
		for _, e := range v.Entries {
			if s.forPerson(e) {
				out = append(out, e)
			}
		}
	}
	sortEntries(out)
	return s.marked(ctx, out)
}

func (s *Surface) forPerson(e Entry) bool {
	if e.Kind != EntryMessage && e.Kind != EntryReplaced {
		return false
	}
	if e.FromNode == s.m.ID && fromLabel(e) == HumanLabel {
		return false
	}
	return len(e.Choices) > 0 && e.Kind == EntryMessage || slices.Contains(e.To, core.Addressee{Node: s.m.ID, Agent: HumanLabel})
}

// answered takes the message that this machine's person answered or reported
// handled off the lists, if the version is still the one listed. Without a
// version it is the one that the person was shown last. For an agent the reply
// itself does this.
func (s *Surface) answered(ctx context.Context, agent, id, version string) {
	if label, err := s.label(agent); err != nil || label != HumanLabel {
		return
	}
	if err := s.resolveIDs(ctx, &id); err != nil {
		return
	}
	qs, err := s.Questions(ctx)
	if err != nil {
		return
	}
	for _, q := range qs {
		if q.ID != id || version != "" && version != q.Version {
			continue
		}
		if version != "" {
			if err := s.m.Showed(ctx, q.Room, HumanLabel, []Entry{q}, true); err != nil {
				return
			}
		}
		_ = s.putAway(ctx, []Entry{q})
	}
}

// putAway marks entries read that the person answered or reported handled.
func (s *Surface) putAway(ctx context.Context, es []Entry) error {
	for _, e := range es {
		if _, _, err := s.m.seen(ctx, e.Room, HumanLabel, []store.Read{{Key: e.Key, Version: e.Version}}, true); err != nil {
			return err
		}
	}
	return nil
}
