package node

import (
	"context"
)

func (s *Surface) roomLabel(ctx context.Context, id string) (string, error) {
	labels, err := s.roomLabels(ctx)
	return labels[id], err
}

func (s *Surface) roomLabels(ctx context.Context) (map[string]string, error) {
	rs, err := s.m.st.LogRooms(ctx)
	if err != nil {
		return map[string]string{}, err
	}
	return s.shownLabels(rs), nil
}

func (s *Surface) withLabels(ctx context.Context, es []Entry, err error) ([]Entry, error) {
	if es, err = s.listed(ctx, es, err); err == nil {
		err = s.markShortShared(ctx, es)
	}
	return es, err
}

func (s *Surface) listed(ctx context.Context, es []Entry, err error) ([]Entry, error) {
	if err != nil || len(es) == 0 {
		return es, err
	}
	return es, s.labelEntries(ctx, entryNodes(es), es)
}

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
	return s.labelEntriesWith(ctx, s.shownLabels(rs), nodes, lists...)
}

func (s *Surface) labelEntriesWith(ctx context.Context, labels map[string]string, nodes []string, lists ...[]Entry) error {
	x, err := s.ids(ctx, nodes)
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
