package node

import (
	"context"
	"slices"
)

// ShowPerson lists as shown to the person here those entries of the page's
// inbox that match, and returns them.
func (s *Surface) ShowPerson(ctx context.Context, memo *PageMemo, room string, match func(Entry) bool) ([]Entry, error) {
	in, err := s.LookAtPage(ctx, memo, room)
	if err != nil {
		return nil, err
	}
	var es []Entry
	kept := map[string]bool{}
	for _, entries := range [][]Entry{in.Entries, in.Questions} {
		for _, e := range entries {
			if e.Kind != EntryRequest && !kept[e.Key] && match(e) {
				kept[e.Key] = true
				es = append(es, e)
			}
		}
	}
	return es, s.Listed(ctx, s.HumanID(), es)
}

// PersonAck reports a question or reply to the person handled and marks it
// read, in one call: the person looked at that version, here or elsewhere. The
// report comes first: if it fails, the message stays listed.
func (s *Surface) PersonAck(ctx context.Context, memo *PageMemo, id, version string) (Sent, error) {
	es, err := s.ShowPerson(ctx, memo, "", func(e Entry) bool { return e.ID == id && e.Version == version })
	if err != nil {
		return Sent{}, err
	}
	h, err := s.Ack(ctx, s.HumanID(), id, version)
	// A room-wide question with choices asks for no report: it is only marked read.
	if NotAddressed(err) && slices.ContainsFunc(es, func(e Entry) bool { return len(e.Choices) > 0 }) {
		err = nil
	}
	if err != nil {
		return Sent{}, err
	}
	return h, s.putAway(ctx, es)
}
