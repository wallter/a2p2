package node

// Room labels and shown ids on the entries the surfaces list.

import (
	"context"
)

// roomLabel is the label of room id ("" if not held).
func (s *Surface) roomLabel(ctx context.Context, id string) (string, error) {
	labels, err := s.roomLabels(ctx)
	return labels[id], err
}

// roomLabels is each held room's label as shown (shownLabels).
func (s *Surface) roomLabels(ctx context.Context) (map[string]string, error) {
	rs, err := s.m.st.LogRooms(ctx)
	if err != nil {
		return map[string]string{}, err
	}
	return s.shownLabels(rs), nil
}

// withLabels is listed, and marks the entries whose short ids would not
// resolve (markShortShared): for views bounded by their limit.
func (s *Surface) withLabels(ctx context.Context, es []Entry, err error) ([]Entry, error) {
	if es, err = s.listed(ctx, es, err); err == nil {
		err = s.markShortShared(ctx, es)
	}
	return es, err
}

// listed fills in the room label of each entry as shown, whether this
// machine wrote it and the ids as shown (marked).
func (s *Surface) listed(ctx context.Context, es []Entry, err error) ([]Entry, error) {
	if err != nil || len(es) == 0 {
		return es, err
	}
	return es, s.labelEntries(ctx, entryNodes(es), es)
}

// labelEntries marks all returned lists in place using one snapshot of
// room labels and ambiguous IDs. nodes includes off-page correspondents.
func (s *Surface) labelEntries(ctx context.Context, nodes []string, lists ...[]Entry) error {
	var size int
	for _, es := range lists {
		size += len(es)
	}
	if size == 0 {
		return nil
	}
	rs, err := s.m.st.LogRooms(ctx)
	if err != nil {
		return err
	}
	labels := s.shownLabels(rs)
	x, _, err := s.idsIn(rs, nodes)
	if err != nil {
		return err
	}
	for _, es := range lists {
		for i := range es {
			es[i].RoomLabel = labels[es[i].Room]
		}
		s.markWith(x, es)
	}
	return nil
}
