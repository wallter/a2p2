package node

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/wire"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func (s *Surface) ResolveRoom(ctx context.Context, name string) (string, error) {
	if name == "" || name == LocalLabel {
		return s.local, nil
	}
	rooms, err := s.m.st.LogRooms(ctx)
	if err != nil {
		return "", err
	}
	return s.resolveRoomIn(name, rooms, nil)
}

func (s *Surface) resolveRoomIn(name string, rooms []store.LogRoom, shown map[string]string) (string, error) {
	if name == LocalLabel {
		return s.local, nil
	}
	for _, r := range rooms {
		if r.ID == name {
			return r.ID, nil
		}
	}
	if core.ValidRoom(name) { // of a room not held here; another could have it for a label
		return "", codedErr(ErrorNotFound, "no room %q here", name)
	}
	if shown == nil {
		shown = s.shownLabels(rooms)
	}
	var ids []string
	for _, r := range rooms {
		if r.ID == s.local {
			continue
		}
		if shown[r.ID] == name || display.EscapeDisplay(shown[r.ID]) == name || r.Label == name || taggedLabel(name, r) {
			ids = append(ids, r.ID)
		}
	}
	switch len(ids) {
	case 0:
		return "", codedErr(ErrorNotFound, "no room %q here", name)
	case 1:
		return ids[0], nil
	}
	return "", userErr("%q could name %d rooms here: use one of their ids: %s", name, len(ids), strings.Join(ids, ", "))
}

const minRoomTagPrefix = 8

func taggedLabel(name string, r store.LogRoom) bool {
	l, tag, ok := strings.Cut(strings.TrimPrefix(name, r.Label), "#")
	return ok && l == "" && strings.HasPrefix(name, r.Label) && len(tag) >= minRoomTagPrefix && strings.HasPrefix(strings.TrimPrefix(r.ID, "r_"), tag)
}

func (s *Surface) roomOf(ctx context.Context, id string) (string, error) {
	_, id = cutNotice(id)
	rooms, err := s.m.st.RecordRooms(ctx, []string{id})
	if err != nil {
		return "", err
	}
	if room, ok := rooms[id]; ok {
		return room, nil
	}
	return "", ErrNotHeld
}

func (s *Surface) dialsOnly() bool {
	return s.net.State == NetworkOutbound || s.net.State == NetworkOn && s.fault() != ""
}

const InviteOutboundText = "this machine only dials out, so no one can reach it to join; " + inviteFromHub

const inviteFromHub = "issue the invite from the hub: a member that listens, is always on, and is an admin of the room (docs/INSTALL.md, Hub deployment), and approve the join there"

const RoomOutboundNote = "nobody can join this room until a member that listens is in it, or until this machine listens"

func (s *Surface) CreateRoom(ctx context.Context, label string) (RoomInfo, error) {
	s.making.Lock()
	defer s.making.Unlock()
	return s.createRoom(ctx, label)
}

// createRoom is CreateRoom with s.making held. It refuses a name that a room
// here has: commands name rooms by it.
func (s *Surface) createRoom(ctx context.Context, label string) (RoomInfo, error) {
	if !core.ValidLabel(label) {
		return RoomInfo{}, userErr("a room label is 1 to 64 letters, digits, '.', '_' or '-', starting with a letter or digit")
	}
	if reservedLocal(label) {
		return RoomInfo{}, userErr("the label %q is reserved for this machine's own room: choose another", LocalLabel)
	}
	taken, err := s.ResolveRoom(ctx, label)
	var ue *UserError
	switch {
	case err == nil:
		return RoomInfo{}, codedErr(ErrorAlreadyDone, "you already have a room called %q (%s). "+
			"Invite to it with a2p2 invite %s, or choose another name", label, taken, label)
	case !errors.As(err, &ue):
		return RoomInfo{}, err
	case ue.Code != ErrorNotFound:
		return RoomInfo{}, codedErr(ErrorAlreadyDone, "you already have rooms called %q; choose another name", label)
	}
	id, err := s.r.CreateRoom(ctx, label)
	if err != nil {
		return RoomInfo{}, err
	}
	info, err := s.r.Info(ctx, id)
	s.named(ctx, []RoomInfo{info})
	if s.dialsOnly() {
		info.Note = RoomOutboundNote
	}
	return info, err
}

func (s *Surface) RoomList(ctx context.Context, room string) ([]RoomInfo, error) {
	if room == "" {
		rs, err := s.r.List(ctx)
		s.named(ctx, rs)
		return rs, err
	}
	id, err := s.ResolveRoom(ctx, room)
	if err != nil {
		return nil, err
	}
	info, err := s.r.Info(ctx, id)
	if err != nil {
		return nil, err
	}
	info.Conflicts, info.MoreConflicts, err = s.m.st.RecentConflicts(ctx, id)
	if err != nil {
		return nil, err
	}
	s.named(ctx, []RoomInfo{info})
	return []RoomInfo{info}, nil
}

func (s *Surface) Invite(ctx context.Context, room, role string, history bool) (Invitation, error) {
	id, addrs, err := s.inviteTarget(ctx, room)
	if err != nil {
		return Invitation{}, err
	}
	return s.r.Invite(ctx, id, role, history, addrs)
}

func (s *Surface) inviteTarget(ctx context.Context, room string) (string, []string, error) {
	id, err := s.ResolveRoom(ctx, room)
	if err != nil {
		return "", nil, err
	}
	if id == s.local {
		return "", nil, codedErr(ErrorNotAllowed, "the local room is this machine only; create a room to share: a2p2 room create LABEL")
	}
	addrs, err := s.inviteAddrs()
	return id, addrs, err
}

func (s *Surface) InviteMaking(ctx context.Context, room, role string, history bool) (inv Invitation, made bool, err error) {
	s.making.Lock()
	defer s.making.Unlock()

	_, err = s.ResolveRoom(ctx, room)
	var ue *UserError
	if errors.As(err, &ue) && ue.Code == ErrorNotFound && core.ValidLabel(room) && !strings.HasPrefix(room, "r_") {
		if _, err := s.inviteAddrs(); err != nil {
			return Invitation{}, false, err
		}
		r, err := s.createRoom(ctx, room)
		if err != nil {
			return Invitation{}, false, err
		}
		room, made = r.ID, true
	}
	inv, err = s.Invite(ctx, room, role, history)
	return inv, made, err
}

func (s *Surface) inviteAddrs() ([]string, error) {
	addrs := s.addrs()
	if fault := s.fault(); len(addrs) == 0 && s.net.State == NetworkOn && fault != "" {
		return nil, codedErr(ErrorNetworkingOff, "networking is on, but %s; a2p2 tries again at least once a minute, or a person can "+
			"choose another port at a terminal: a2p2 net on HOST:PORT. Until it listens, %s", fault, inviteFromHub)
	}
	if len(addrs) == 0 && s.dialsOnly() {
		return nil, codedErr(ErrorNetworkingOff, InviteOutboundText)
	}
	if len(addrs) == 0 && s.net.State == NetworkOn {
		return nil, codedErr(ErrorNetworkingOff, "networking is on, but this machine knows no address of its own that another machine could reach "+
			"(is it connected to a network?); a person can name one at a terminal: a2p2 net on HOST:PORT")
	}
	if len(addrs) == 0 {
		return nil, codedErr(ErrorNetworkingOff, "networking is %s here, so no machine could reach this one to join; "+
			"a person can turn the listener on at a terminal: a2p2 net on", s.net.State)
	}

	out := make([]string, 0, wire.MaxAddrs)
	for _, a := range addrs {
		if len(out) < wire.MaxAddrs && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out, nil
}

func (s *Surface) member(room, node string) (string, error) {
	st, err := s.r.State(room)
	if err != nil {
		return "", err
	}
	if len(node) < MinMachinePrefix {
		return "", userErr("name the machine by its node id (at least its first %d hex digits)", MinMachinePrefix)
	}
	var got []string
	for _, m := range st.Members {
		if strings.HasPrefix(m, node) {
			got = append(got, m)
		}
	}
	switch len(got) {
	case 0:
		return "", codedErr(ErrorNotFound, "no member %q in the room", node)
	case 1:
		return got[0], nil
	}
	return "", userErr("%q names several members; give more of the node id", node)
}

func (s *Surface) Admin(ctx context.Context, room, node string) (store.Request, error) {
	return s.change(ctx, room, node, core.EntryAdmin)
}

func (s *Surface) Remove(ctx context.Context, room, node string) (store.Request, error) {
	return s.change(ctx, room, node, core.EntryRemove)
}

func (s *Surface) change(ctx context.Context, room, node string, k core.EntryKind) (store.Request, error) {
	id, err := s.ResolveRoom(ctx, room)
	if err != nil {
		return store.Request{}, err
	}
	target, err := s.member(id, node)
	if err != nil {
		return store.Request{}, err
	}
	return s.r.Propose(ctx, id, Change{Kind: k, Target: target})
}

func (s *Surface) Leave(ctx context.Context, room string) error {
	id, err := s.ResolveRoom(ctx, room)
	if err != nil {
		return err
	}
	if id == s.local {
		return codedErr(ErrorNotAllowed, "the local room cannot be left")
	}
	return s.r.Leave(ctx, id)
}

func (s *Surface) CancelJoin(ctx context.Context, name string) error {
	js, err := s.m.st.Joins(ctx, store.JoinAccepted)
	if err != nil {
		return err
	}
	var ids []string
	for _, j := range js {
		if (j.Room == name || j.Label == name || display.EscapeDisplay(j.Label) == name) && !slices.Contains(ids, j.Room) {
			ids = append(ids, j.Room)
		}
	}
	switch len(ids) {
	case 0:
		if _, err := s.ResolveRoom(ctx, name); err != nil {
			return err
		}
		return joinCompleted(name)
	case 1:
	default:
		return userErr("%q could name %d rooms this machine is joining: use one of their ids: %s", name, len(ids), strings.Join(ids, ", "))
	}
	if err := s.m.st.CancelJoins(ctx, ids[0], s.m.now()); !errors.Is(err, store.ErrStaleGeneration) {
		return err
	}
	return joinCompleted(name)
}

func joinCompleted(name string) error {
	name = display.EscapeDisplay(name)
	return codedErr(ErrorAlreadyDone, "the join completed: this machine holds room %s now, and nothing was cancelled or deleted. "+
		"To leave the room, run: a2p2 room leave %s", name, name)
}

func (s *Surface) readRooms(ctx context.Context, room string) ([]store.LogRoom, error) {
	if room != "" {
		return []store.LogRoom{{ID: room}}, nil
	}
	rs, err := s.m.st.LogRooms(ctx)
	if err != nil {
		return nil, err
	}
	for i, r := range rs {
		if r.ID == s.local {
			copy(rs[1:i+1], rs[:i])
			rs[0] = r
			break
		}
	}
	return rs, nil
}

func (s *Surface) rooms(ctx context.Context, name string) ([]store.LogRoom, error) {

	if name == LocalLabel || name == s.local {
		return []store.LogRoom{{ID: s.local, Label: LocalLabel}}, nil
	}
	rs, err := s.readRooms(ctx, "")
	if err != nil {
		return nil, err
	}
	shown := s.shownLabels(rs)
	if name != "" {
		id, err := s.resolveRoomIn(name, rs, shown)
		if err != nil {
			return nil, err
		}
		for _, r := range rs {
			if r.ID == id {
				r.Label = shown[id]
				return []store.LogRoom{r}, nil
			}
		}
		return nil, codedErr(ErrorNotFound, "no room %q here", name)
	}
	for i := range rs {
		rs[i].Label = shown[rs[i].ID]
	}
	return rs, nil
}
