package node

import (
	"context"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
)

type RequestView struct {
	ID          string
	Kind        string
	Action      string
	Room        string
	RoomLabel   string
	Machine     string
	Fingerprint string
	Name        string

	NameFrom string

	RecordedName string
	Role         string
	History      bool
	Seconding    bool
	Created      time.Time
	Deadline     time.Time
	Text         string

	Warning string

	Send *SendView
}

func (s *Surface) Describe(ctx context.Context, q store.Request) (RequestView, error) {
	label := ""
	var members []MemberInfo
	if q.Room != "" {
		lr, err := s.m.st.LogRoom(ctx, q.Room)
		if err != nil {
			return RequestView{}, err
		}
		label = shownLabel(ctx, s.m.st, s.m.ID, q.Room, lr.Label)
		if s.r != nil && q.Kind != store.RequestSendFiles {
			members = s.r.memberNames(q.Room)
		}
	}

	v := RequestView{ID: q.ID, Kind: q.Kind, Action: q.Action, Room: q.Room, RoomLabel: label, Machine: q.Node,
		Fingerprint: Fingerprint(q.Node), Name: q.Name, NameFrom: nameFrom(q), RecordedName: recordedName(members, q.Node),
		Role: q.Role, History: q.History, Seconding: q.Seconds != "",
		Created: q.Created, Deadline: q.Deadline, Text: requestText(q, label, members)}
	if q.Action == ActionRemove && q.Room != "" && s.r != nil && s.r.OnlyReached(q.Room, q.Node) {
		v.Warning = OnlyReachedWarning(q.Node, recordedName(members, q.Node))
	}
	if q.Kind == store.RequestSendFiles {
		v.Machine, v.Fingerprint = "", ""
		v.Deadline = q.Created.Add(core.StagingLife)
		if err := s.describeSend(ctx, q, &v); err != nil {
			return RequestView{}, err
		}
	}
	return v, nil
}

func OnlyReachedWarning(node, name string) string {
	m := "machine " + Fingerprint(node)
	if name != "" {
		m += " (" + display.Isolate(display.EscapeDisplay(name)) + ")"
	}
	return m + " is the only member of this room this machine has exchanged with in the last hour. " +
		"Once it is removed, this machine may reach no other member, and no other member may learn of the " +
		"removal from this machine until one is reached."
}

func (s *Surface) Waiting(ctx context.Context) ([]RequestView, error) {
	qs, err := s.r.Requests(ctx)
	if err != nil {
		return nil, err
	}
	return s.requestViews(ctx, qs)
}

func (s *Surface) requestViews(ctx context.Context, qs []store.Request) ([]RequestView, error) {
	out := make([]RequestView, 0, len(qs))
	for _, q := range qs {
		v, err := s.Describe(ctx, q)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}
