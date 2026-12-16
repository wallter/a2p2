package node

// The rooms of the surfaces: naming a room, creating, listing, inviting, changing members and leaving; and the rooms this machine holds.

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// ---- rooms ----

// ResolveRoom accepts a room id or a label; empty and "local" mean the
// local room, whatever another room is labelled. Otherwise a name may
// match a room by its label as shown (ShownLabels, "ops#1a2b3c4d"), as an
// agent result escapes it (EscapeDisplay), as stored, or as the stored
// label with "#" and the start of the room's id. A name that matches
// more than one room is an error naming them, so a label shown before a
// room arrived never picks another room.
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

// resolveRoomIn matches against stored labels and the display names
// derived from the same room list. An exact ID needs no display names.
func (s *Surface) resolveRoomIn(name string, rooms []store.LogRoom, shown map[string]string) (string, error) {
	if name == LocalLabel {
		return s.local, nil
	}
	for _, r := range rooms {
		if r.ID == name {
			return r.ID, nil
		}
	}
	if shown == nil {
		shown = s.shownLabels(rooms)
	}
	var ids []string
	for _, r := range rooms {
		if r.ID == s.local {
			continue // named by "local" and its id only
		}
		if shown[r.ID] == name || EscapeDisplay(shown[r.ID]) == name || r.Label == name || taggedLabel(name, r) {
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

// taggedLabel reports whether name is r's stored label, "#" and at least
// the first 8 characters of r's id (ShownLabels).
func taggedLabel(name string, r store.LogRoom) bool {
	l, tag, ok := strings.Cut(strings.TrimPrefix(name, r.Label), "#")
	return ok && l == "" && strings.HasPrefix(name, r.Label) && len(tag) >= 8 && strings.HasPrefix(strings.TrimPrefix(r.ID, "r_"), tag)
}

// roomOf finds the room holding record id (a message, or the record a
// notice's key names).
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

// dialsOnly: this machine listens on nothing, by choice (outbound) or
// because the listener it asked for failed (on, with a fault).
func (s *Surface) dialsOnly() bool {
	return s.net.State == NetworkOutbound || s.net.State == NetworkOn && s.fault() != ""
}

// InviteOutboundText is the refusal of an invite on a machine that only
// dials out, and the way out of it.
const InviteOutboundText = "this machine only dials out, so no one can reach it to join; issue the invite from the hub: " +
	"a member that listens, is always on, and is an admin of the room (docs/INSTALL.md, Hub deployment), and approve the join there"

// RoomOutboundNote is said beside a room created on a machine that only
// dials out.
const RoomOutboundNote = "nobody can join this room until a member that listens is in it, or until this machine listens"

// CreateRoom creates a room with this machine as its only member and admin.
func (s *Surface) CreateRoom(ctx context.Context, label string) (RoomInfo, error) {
	if !core.ValidLabel(label) {
		return RoomInfo{}, userErr("a room label is 1 to 64 letters, digits, '.', '_' or '-', starting with a letter or digit")
	}
	if reservedLocal(label) {
		return RoomInfo{}, userErr("the label %q is reserved for this machine's own room: choose another", LocalLabel)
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

// RoomList is room/list: every room, or one.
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

// Invite issues an invite to room; this machine must listen, since the
// joiner reaches it at its addresses. An invite decides nothing: the
// admin machine's person approves the accept it leads to.
func (s *Surface) Invite(ctx context.Context, room, role string, history bool) (Invitation, error) {
	id, addrs, err := s.inviteTarget(ctx, room)
	if err != nil {
		return Invitation{}, err
	}
	return s.r.Invite(ctx, id, role, history, addrs)
}

// inviteTarget is the room an invite is for and the addresses it
// carries.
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

// InviteMaking is Invite for a room that may not exist: a label that names
// no room here becomes a new room, with this machine as its admin, once
// this machine has an address to invite to. made reports that.
func (s *Surface) InviteMaking(ctx context.Context, room, role string, history bool) (inv Invitation, made bool, err error) {
	s.making.Lock()
	defer s.making.Unlock()
	// An id, or a name no room can have, stays a mistake.
	_, err = s.ResolveRoom(ctx, room)
	var ue *UserError
	if errors.As(err, &ue) && ue.Code == ErrorNotFound && core.ValidLabel(room) && !strings.HasPrefix(room, "r_") {
		if _, err := s.inviteAddrs(); err != nil {
			return Invitation{}, false, err
		}
		r, err := s.CreateRoom(ctx, room)
		if err != nil {
			return Invitation{}, false, err
		}
		room, made = r.ID, true
	}
	inv, err = s.Invite(ctx, room, role, history)
	return inv, made, err
}

// inviteAddrs is the addresses an invite of this machine carries.
func (s *Surface) inviteAddrs() ([]string, error) {
	addrs := s.addrs()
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
	// At most MaxAddrs, without repeats, in a new slice (addrs is the
	// run's own).
	out := make([]string, 0, MaxAddrs)
	for _, a := range addrs {
		if len(out) < MaxAddrs && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out, nil
}

// member resolves a machine named by its node id or a unique prefix of at
// least 8 hex digits among the room's current members.
func (s *Surface) member(room, node string) (string, error) {
	st, err := s.r.State(room)
	if err != nil {
		return "", err
	}
	if len(node) < 8 {
		return "", userErr("name the machine by its node id (at least its first 8 hex digits)")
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

// Admin proposes making a member an admin; confirm decides it, and no
// agent tool reaches confirm (P3).
func (s *Surface) Admin(ctx context.Context, room, node string) (store.Request, error) {
	return s.change(ctx, room, node, core.EntryAdmin)
}

// Remove proposes removing a member; confirm decides it, and no agent
// tool reaches confirm (P3).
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

// Leave stops carrying room. The local room cannot be left.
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

// readRooms selects an already resolved room or all held rooms, local
// first. Scans that only need IDs can skip computing display labels.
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

// rooms returns one room or all rooms (local first). Only ID and the
// display Label are guaranteed. Resolve names before replacing stored labels.
func (s *Surface) rooms(ctx context.Context, name string) ([]store.LogRoom, error) {
	// The local room has a fixed ID and reserved display name. The
	// subsequent read still checks membership and registration.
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
