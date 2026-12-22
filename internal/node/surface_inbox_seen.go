// After a read: the receipts of what it showed, and its confirmation.

package node

import (
	"context"
	"maps"
	"strings"

	"github.com/wallter/a2p2/internal/store"
)

func (s *Surface) Listed(ctx context.Context, agent string, es []Entry) error {
	label, err := s.label(agent)
	if err != nil {
		return err
	}
	_, err = s.showed(ctx, label, es, true)
	return err
}

func (s *Surface) showed(ctx context.Context, label string, es []Entry, inbox bool) (map[string]bool, error) {
	byRoom, gone := map[string][]Entry{}, map[string]bool{}
	var order []string
	for _, e := range es {
		if byRoom[e.Room] == nil {
			order = append(order, e.Room)
		}
		byRoom[e.Room] = append(byRoom[e.Room], e)
	}
	for _, room := range order {
		keys, err := s.m.showed(ctx, room, label, byRoom[room], inbox)
		if err != nil {
			return nil, err
		}
		maps.Copy(gone, keys)
	}
	return gone, nil
}

func (s *Surface) Seen(ctx context.Context, agent string, reads []store.Read) ([]SeenResult, error) {
	label, err := s.label(agent)
	if err != nil {
		return nil, err
	}
	res, _, err := s.seen(ctx, label, reads)
	if err == nil {
		s.reported.confirmed(label, res)
	}
	return res, err
}

func (s *Surface) SeenNext(ctx context.Context, agent string, reads []store.Read, room string, o InboxOpts) ([]SeenResult, InboxView, error) {
	label, err := s.label(agent)
	if err != nil {
		return nil, InboxView{}, err
	}
	res, passed, err := s.seen(ctx, label, reads)
	if err != nil {
		return nil, InboxView{}, err
	}
	o.passed = passed
	next, err := s.Inbox(ctx, agent, room, o)
	if err != nil || len(next.Entries) == 0 {
		s.reported.confirmed(label, res)
	}
	return res, next, err
}

func (s *Surface) seen(ctx context.Context, label string, reads []store.Read) (out []SeenResult, older int, err error) {
	reads, shared, err := s.fullKeys(ctx, reads)
	if err != nil {
		return nil, 0, err
	}
	ids := make([]string, 0, len(reads))
	for _, rd := range reads {
		if !strings.HasPrefix(rd.Key, "q_") {
			_, id := cutNotice(rd.Key)
			ids = append(ids, id)
		}
	}
	rooms, err := s.m.st.RecordRooms(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	out = make([]SeenResult, len(reads))
	byRoom := map[string][]int{}
	var order []string
	for i, rd := range reads {
		out[i] = SeenResult{Key: rd.Key, Version: rd.Version, Reason: SeenNotShown}
		if full := shared[i]; full != nil {
			out[i].Reason, out[i].Full = SeenAmbiguous, full
			continue
		}
		if strings.HasPrefix(rd.Key, "q_") {
			if out[i], err = s.seenRequest(ctx, label, rd.Key); err != nil {
				return nil, 0, err
			}
			continue
		}
		_, id := cutNotice(rd.Key)
		room, ok := rooms[id]
		if !ok {
			continue
		}
		if byRoom[room] == nil {
			order = append(order, room)
		}
		byRoom[room] = append(byRoom[room], i)
	}
	for _, room := range order {
		if s.r != nil && s.r.isQuarantined(room) {

			continue
		}
		idx := byRoom[room]
		rs := make([]store.Read, len(idx))
		for k, i := range idx {
			rs[k] = reads[i]
		}
		res, n, err := s.m.seen(ctx, room, label, rs)
		if err != nil {
			return nil, 0, err
		}
		older += n
		for k, i := range idx {
			if k < len(res) {
				out[i] = res[k]
			}
		}
	}
	return out, older, nil
}
