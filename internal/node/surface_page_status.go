// What the open page asks for every few seconds, with the version texts that tell
// it what to load again.

package node

import (
	"context"
	"fmt"
	"maps"
	"slices"
)

type PageStatusView struct {
	RoomActivity map[string]int64
	RoomVersions map[string]string
	Status       StatusView
	Alerts       []Alert // PageAlerts
	Requests     []RequestView
}

func (s *Surface) PageStatus(ctx context.Context) (PageStatusView, error) {
	pending, err := s.r.Requests(ctx)
	if err != nil {
		return PageStatusView{}, err
	}
	rooms, pending, err := s.r.listWithRequests(pending)
	if err != nil {
		return PageStatusView{}, err
	}
	report, err := s.r.reportForRooms(ctx, rooms)
	if err != nil {
		return PageStatusView{}, err
	}
	alerts, err := s.pageAlerts(ctx, report)
	if err != nil {
		return PageStatusView{}, err
	}
	st, err := s.statusForRooms(ctx, report, consoleStatus)
	if err != nil {
		return PageStatusView{}, err
	}
	// The page asks every few seconds: it gets the short list.
	st.Agents, st.Levels, st.AgentsOmitted = ShortList(st.Agents, st.Levels, s.m.now())
	requests, err := s.requestViews(ctx, pending)
	if err != nil {
		return PageStatusView{}, err
	}
	activity, err := s.RoomActivity(ctx)
	if err != nil {
		return PageStatusView{}, err
	}
	versions, err := s.RoomVersions(ctx, slices.Collect(maps.Keys(activity)))
	if err != nil {
		return PageStatusView{}, err
	}
	return PageStatusView{RoomActivity: activity, RoomVersions: versions, Status: st, Alerts: alerts, Requests: requests}, nil
}

// HistoryVersion is another text once a message, a room or a request may have
// changed. It begins anew with each start of the daemon.
func (s *Surface) HistoryVersion(ctx context.Context) (string, error) {
	version := s.m.st.InboxChanges()
	expired, err := s.m.st.ExpiredCreations(ctx, s.m.now())
	var last int64
	for _, at := range expired {
		last = max(last, at)
	}
	return fmt.Sprintf("%d/%d", version, last), err
}

// RoomVersions gives for each of rooms another text once its messages may look
// different: a message, an edit, a withdrawal, a mark, a file, a name or the end of
// a text. What an agent read or a message elsewhere changes none.
func (s *Surface) RoomVersions(ctx context.Context, rooms []string) (map[string]string, error) {
	expired, err := s.m.st.ExpiredCreations(ctx, s.m.now())
	out := make(map[string]string, len(rooms))
	for _, id := range rooms {
		out[id] = fmt.Sprintf("%d/%d", s.m.st.RoomVersion(id), expired[id])
	}
	return out, err
}

// RoomActivity is the time of the newest message of each room.
func (s *Surface) RoomActivity(ctx context.Context) (map[string]int64, error) {
	return s.m.st.RoomActivity(ctx)
}
