package node

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

const maxGivenTo = 2 * core.MaxTo

type sendRoute struct {
	room     string
	noShared bool
	unscoped bool
	pinned   map[string]string
}

type roomState struct {
	info RoomInfo
	st   members.State
}

func (s *Surface) sharedRooms(ctx context.Context) ([]roomState, error) {
	rooms, err := s.r.List(ctx)
	if err != nil {
		return nil, err
	}
	var shared []roomState
	for _, r := range rooms {
		if r.ID == s.local {
			continue
		}
		st, err := s.r.State(r.ID)
		if err != nil {
			continue
		}
		shared = append(shared, roomState{info: r, st: st})
	}
	return shared, nil
}

func (s *Surface) resolveRoomForAddressees(ctx context.Context, to []string) (sendRoute, error) {
	if len(to) == 1 && to[0] == Everyone {
		return sendRoute{room: s.local}, nil
	}
	given := make(map[string]bool, min(len(to), maxGivenTo+1))
	remoteSet := map[string]bool{}
	remoteGiven := map[string]string{}
	var remote []string
	for _, a := range to {
		if given[a] {
			continue
		}
		given[a] = true
		if len(given) > maxGivenTo {
			return sendRoute{}, userErr("a message's to gives at most %d names; write each agent once", maxGivenTo)
		}
		l, prefix, ok := strings.Cut(a, "@")
		if !ok || !core.ValidLabel(l) || len(prefix) < MinMachinePrefix {
			continue
		}
		if strings.HasPrefix(s.m.ID, prefix) {
			continue
		}
		if !remoteSet[prefix] {
			remoteSet[prefix] = true
			remoteGiven[prefix] = a
			remote = append(remote, prefix)
		}
	}
	if len(remote) == 0 {
		if err := s.bareNamesElsewhere(ctx, to); err != nil {
			return sendRoute{}, err
		}
		return sendRoute{room: s.local}, nil
	}
	shared, err := s.sharedRooms(ctx)
	if err != nil {
		return sendRoute{}, err
	}
	allMembers := map[string]bool{s.m.ID: true}
	for _, sr := range shared {
		for _, m := range sr.st.Members {
			allMembers[m] = true
		}
	}
	uniqueNodes := make([]string, 0, len(allMembers))
	for m := range allMembers {
		uniqueNodes = append(uniqueNodes, m)
	}
	pinned := make(map[string]string, len(remote))
	for _, prefix := range remote {
		got := machinesWithPrefix(uniqueNodes, prefix)
		if len(got) > 1 {
			return sendRoute{}, userErr("%q names %d machines across rooms here that share that short id: use the full id peers lists or pass --room ROOM", remoteGiven[prefix], len(got))
		}
		if len(got) == 0 {
			return sendRoute{room: s.local, noShared: true}, nil
		}
		pinned[prefix] = got[0]
	}
	var matches []RoomInfo
	for _, sr := range shared {
		ok := true
		for _, prefix := range remote {
			if !slices.Contains(sr.st.Members, pinned[prefix]) {
				ok = false
				break
			}
		}
		if ok {
			matches = append(matches, sr.info)
		}
	}
	switch len(matches) {
	case 0:
		return sendRoute{room: s.local, noShared: true}, nil
	case 1:
		return sendRoute{room: matches[0].ID, pinned: pinned}, nil
	default:
		names := make([]string, len(matches))
		for i, r := range matches {
			names[i] = display.EscapeDisplay(r.Label) + " (" + r.ID + ")"
		}
		return sendRoute{}, userErr("remote recipient(s) belong to %d shared rooms (%s); pass --room ROOM", len(matches), strings.Join(names, ", "))
	}
}

func (s *Surface) usableRooms(ctx context.Context) ([]roomState, error) {
	shared, err := s.sharedRooms(ctx)
	return slices.DeleteFunc(shared, func(sr roomState) bool {
		return s.r.isQuarantined(sr.info.ID) || !slices.Contains(sr.st.Members, s.m.ID)
	}), err
}

func (s *Surface) bareNamesElsewhere(ctx context.Context, to []string) error {
	var names []string
	for _, a := range to {
		if core.ValidLabel(a) && core.CleanLabel(a) == a && !IsPerson(a) && a != Everyone && !slices.Contains(names, a) {
			names = append(names, a)
		}
	}
	if len(names) == 0 {
		return nil
	}
	shared, err := s.usableRooms(ctx)
	if err != nil {
		return err
	}
	shared = slices.DeleteFunc(shared, func(sr roomState) bool { return len(sr.st.Members) < 2 })
	if len(shared) == 0 {
		return nil
	}
	found := map[core.Addressee][]string{}
	if err := s.m.st.View(ctx, func(rd *store.Reader) error {
		for _, name := range names {
			local, err := rd.HasProfile(s.agentID(name, s.m.ID))
			if err != nil {
				return err
			}
			if local {
				continue
			}
			for _, sr := range shared {
				wrote, err := rd.WroteAs(sr.info.ID, name)
				if err != nil {
					return err
				}
				for _, n := range wrote {
					if n != s.m.ID && slices.Contains(sr.st.Members, n) {
						a := core.Addressee{Node: n, Agent: name}
						found[a] = append(found[a], display.EscapeDisplay(sr.info.Label))
					}
				}
			}
		}
		return nil
	}); err != nil || len(found) == 0 {
		return err
	}
	var nodes []string
	for a := range found {
		nodes = append(nodes, a.Node)
	}
	x, err := s.ids(ctx, nodes)
	if err != nil {
		return err
	}
	var unknown, choices []string
	for _, name := range names {
		var at []core.Addressee
		for a := range found {
			if a.Agent == name {
				at = append(at, a)
			}
		}
		if len(at) == 0 {
			continue
		}
		unknown = append(unknown, name)
		slices.SortFunc(at, func(a, b core.Addressee) int { return strings.Compare(a.Node, b.Node) })
		for _, a := range at {
			rooms := "room " + found[a][0]
			if n := len(found[a]); n > 1 {
				rooms = "rooms " + strings.Join(found[a][:n-1], ", ") + " and " + found[a][n-1]
			}
			choices = append(choices, x.agent(name, a.Node)+" is in "+rooms)
		}
	}
	send := "Send to that id"
	if len(choices) > 1 {
		send = "Send to the ids you mean"
	}
	for a := range found {
		in := 0
		for _, sr := range shared {
			if slices.Contains(sr.st.Members, a.Node) {
				in++
			}
		}
		if in > 1 {
			send += " with --room ROOM"
			break
		}
	}
	quoted := make([]string, len(unknown))
	for i, name := range unknown {
		quoted[i] = strconv.Quote(name)
	}
	return userErr("no agent %s is registered on this machine; %s. %s, or add --room %s to leave the message here for a future %s",
		strings.Join(quoted, " or "), strings.Join(choices, ", "), send, LocalLabel, strings.Join(unknown, " or "))
}
