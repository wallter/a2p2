package node

import (
	"context"
	"github.com/wallter/a2p2/internal/display"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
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
	return len(e.Choices) > 0 || slices.Contains(e.To, core.Addressee{Node: s.m.ID, Agent: HumanLabel})
}

// answered marks as read the question that this machine's person answered, if
// the version answered is still the one listed. For an agent the reply itself
// does this.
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
		if q.ID != id || version != q.Version {
			continue
		}
		if err := s.m.Showed(ctx, q.Room, HumanLabel, []Entry{q}, true); err != nil {
			return
		}
		_, _ = s.m.Seen(ctx, q.Room, HumanLabel, []store.Read{{Key: q.Key, Version: q.Version}})
	}
}

func Asks(e Entry) bool { return len(e.Choices) > 0 || e.Parent == "" }
