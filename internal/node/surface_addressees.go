package node

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

func (s *Surface) participants(ctx context.Context, room, sender, parent string) ([]core.Addressee, int, error) {
	st, err := s.r.State(room)
	if err != nil {
		return nil, 0, err
	}
	member := map[string]bool{}
	for _, m := range st.Members {
		member[m] = true
	}
	self := core.Addressee{Node: s.m.ID, Agent: sender}
	seen := map[core.Addressee]bool{self: true}
	var out []core.Addressee
	omitted := 0
	add := func(author, agent string, always bool) {
		a := core.Addressee{Node: author, Agent: agent}
		if seen[a] || !always && !member[a.Node] {
			return
		}
		seen[a] = true
		if len(out) == core.MaxTo {
			omitted++
			return
		}
		out = append(out, a)
	}
	err = s.m.st.View(ctx, func(rd *store.Reader) error {
		p, ok, err := rd.Record(room, parent)
		if err != nil || !ok {
			return err
		}
		f := p.Record.Fields()
		root := f.Thread
		if root == "" {
			root = parent
		}
		add(p.Record.Author(), f.Agent, true)
		return rd.ThreadWriters(room, root, func(author, agent string) { add(author, agent, false) })
	})
	if err != nil {
		return nil, 0, err
	}
	return out, omitted, nil
}

const maxGivenTo = 2 * core.MaxTo

type sendRoute struct {
	room     string
	noShared bool
	pinned   map[string]string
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
		return sendRoute{room: s.local}, nil
	}
	rooms, err := s.r.List(ctx)
	if err != nil {
		return sendRoute{}, err
	}
	type sharedRoom struct {
		info RoomInfo
		st   members.State
	}
	var shared []sharedRoom
	allMembers := map[string]bool{s.m.ID: true}
	for _, r := range rooms {
		if r.ID == s.local {
			continue
		}
		st, err := s.r.State(r.ID)
		if err != nil {
			continue
		}
		shared = append(shared, sharedRoom{info: r, st: st})
		for _, m := range st.Members {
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

func (s *Surface) addressees(ctx context.Context, room string, to []string) ([]core.Addressee, error) {
	return s.addresseesWith(ctx, room, to, sendRoute{room: room})
}

func (s *Surface) addresseesWith(ctx context.Context, room string, to []string, route sendRoute) ([]core.Addressee, error) {
	st, err := s.r.State(room)
	if err != nil {
		return nil, err
	}
	var out []core.Addressee
	given := map[string]bool{}
	for _, a := range to {
		if given[a] {
			continue
		}
		given[a] = true
		if len(given) > maxGivenTo {
			return nil, userErr("a message's to gives at most %d names; write each agent once", maxGivenTo)
		}
		if a == Everyone {
			return nil, userErr("everyone is the only addressee when given")
		}
		if a == HumanLabel {
			out = append(out, core.Addressee{Node: s.m.ID, Agent: HumanLabel})
			continue
		}
		l, node, ok := strings.Cut(a, "@")
		if !ok && core.ValidLabel(l) {
			one, err := s.agentNamed(ctx, st, room, l)
			if err != nil {
				return nil, err
			}
			out = append(out, one)
			continue
		}
		if !ok || !core.ValidLabel(l) || len(node) < MinMachinePrefix {
			if ok && core.ValidLabel(l) {

				return nil, s.noMachine(ctx, st, room, a, false)
			}
			return nil, userErr("%q is not an agent id (label@machine, as peers and a2p2 status list them; or human, or everyone)", a)
		}
		if exact, ok := route.pinned[node]; ok {
			if !slices.Contains(st.Members, exact) {
				return nil, s.noMachine(ctx, st, room, a, false)
			}
			out = append(out, core.Addressee{Node: exact, Agent: l})
			continue
		}
		got := machinesWithPrefix(st.Members, node)
		if len(got) > 1 {
			return nil, ambiguousMachine(a, len(got))
		}
		if len(got) != 1 {
			return nil, s.noMachine(ctx, st, room, a, route.noShared)
		}
		out = append(out, core.Addressee{Node: got[0], Agent: l})
	}
	slices.SortFunc(out, func(a, b core.Addressee) int {
		return cmp.Or(strings.Compare(a.Node, b.Node), strings.Compare(a.Agent, b.Agent))
	})
	if out = slices.Compact(out); len(out) > core.MaxTo {
		return nil, tooManyTo()
	}
	return out, nil
}

func tooManyTo() error {
	return userErr("a message names at most %d agents. Split the intended recipients into smaller groups", core.MaxTo)
}

func (s *Surface) agentNamed(ctx context.Context, st members.State, room, label string) (core.Addressee, error) {
	if room == s.local && !IsPerson(label) && core.CleanLabel(label) == label {
		return core.Addressee{Node: s.m.ID, Agent: label}, nil
	}
	var nodes []string
	if err := s.m.st.View(ctx, func(rd *store.Reader) error {
		local, err := rd.HasProfile(s.agentID(label, s.m.ID))
		if err != nil {
			return err
		}
		if local {
			nodes = append(nodes, s.m.ID)
		}
		wrote, err := rd.WroteAs(room, label)
		for _, n := range wrote {
			if slices.Contains(st.Members, n) && !slices.Contains(nodes, n) {
				nodes = append(nodes, n)
			}
		}
		return err
	}); err != nil {
		return core.Addressee{}, err
	}
	switch len(nodes) {
	case 0:
		return core.Addressee{}, userErr("no agent %q is known in this room yet: one on this machine once it has used a2p2 (an inbox read is enough), one on another once its first message here arrives; or write %s@MACHINE-ID (a2p2 status lists machines)", label, label)
	case 1:
		return core.Addressee{Node: nodes[0], Agent: label}, nil
	}
	x, err := s.ids(ctx, nodes)
	if err != nil {
		return core.Addressee{}, err
	}
	ids := make([]string, len(nodes))
	for i, n := range nodes {
		ids[i] = x.agent(label, n)
	}
	return core.Addressee{}, userErr("%q could be %s: say which", label, strings.Join(ids, " or "))
}

func (s *Surface) noMachine(ctx context.Context, st members.State, room, given string, noShared bool) error {
	names := map[string]string{}
	for _, m := range s.r.memberNames(room) {
		if m.Name != "" {
			names[m.Node] = m.Name
		}
	}
	if names[s.m.ID] == "" && s.name != "" {
		names[s.m.ID] = s.name
	}
	admins, _ := s.m.st.AdminNames(ctx)
	for n, nm := range admins {
		if nm != "" && names[n] == "" {
			names[n] = nm
		}
	}
	x, err := s.ids(ctx, st.Members)
	if err != nil {
		return err
	}
	var shown []string
	for _, n := range st.Members {
		if nm := names[n]; nm != "" {
			shown = append(shown, nm+" ("+x.node(n)+")")
		} else {
			shown = append(shown, x.node(n))
		}
	}
	if noShared {
		return userErr("%q names no machine of any shared room here; write label@ID with one of this room's machines: %s", given, strings.Join(shown, ", "))
	}
	return userErr("%q names no machine of this room; write label@ID with one of its machines: %s", given, strings.Join(shown, ", "))
}

const MinMachinePrefix = 8

func machinesWithPrefix(members []string, prefix string) []string {
	var got []string
	for _, m := range members {
		if strings.HasPrefix(m, prefix) {
			got = append(got, m)
		}
	}
	return got
}

func ambiguousMachine(given string, n int) error {
	return userErr("%q names %d machines in this room that share that short id: use the full id peers lists", given, n)
}
