package node

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// All, as the only addressee of a reply, is everybody of the thread: the author
// of the message answered, all who wrote in the thread and all whom its messages
// name. An agent with this label is named with its machine.
const All = "all"

func (in SendInput) toAll() bool { return in.ReplyTo != "" && len(in.To) == 1 && in.To[0] == All }

// addressReply addresses a reply that names nobody: to the author of the message
// answered, or, with all, to everybody of its thread. notTold is who is in the
// thread and does not get it. A reply to the sender's own message goes to those
// that message named.
func (s *Surface) addressReply(ctx context.Context, room, sender, parent string, all bool) (to, notTold []core.Addressee, err error) {
	st, err := s.r.State(room)
	if err != nil {
		return nil, nil, err
	}
	self := core.Addressee{Node: s.m.ID, Agent: sender}
	seen := map[core.Addressee]bool{self: true}
	var rest []core.Addressee
	add := func(list *[]core.Addressee, a core.Addressee) {
		if !seen[a] {
			seen[a] = true
			*list = append(*list, a)
		}
	}
	member := func(a core.Addressee) {
		if slices.Contains(st.Members, a.Node) {
			add(&rest, a)
		}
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
		add(&to, core.Addressee{Node: p.Record.Author(), Agent: f.Agent})
		if len(to) == 0 {
			for _, a := range f.To {
				add(&to, a)
			}
		}
		if err := rd.ThreadWriters(room, root, func(author, agent string) { member(core.Addressee{Node: author, Agent: agent}) }); err != nil {
			return err
		}
		return rd.ThreadAddressees(room, root, member)
	})
	if all || len(to) == 0 {
		to, rest = append(to, rest...), nil
		if len(to) > core.MaxTo {
			to, rest = to[:core.MaxTo], to[core.MaxTo:]
		}
	}
	return to, rest, err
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
				if node != "" && len(node) < MinMachinePrefix && core.IsLowerHex(node) {
					return nil, s.shortMachine(ctx, st, a, l, node, route.unscoped)
				}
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
	names := s.machineNames(ctx, room)
	if id, err := s.namedMachine(ctx, st, room, given); id != "" || err != nil {
		if err != nil {
			return err
		}
		return userErr("%q names no machine of this room by id; for the machine calling itself that, write %s", given, id)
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

func (s *Surface) shortMachine(ctx context.Context, st members.State, given, label, prefix string, unscoped bool) error {
	nodes := slices.Clone(st.Members)
	if unscoped {
		shared, err := s.usableRooms(ctx)
		if err != nil {
			return err
		}
		for _, sr := range shared {
			nodes = append(nodes, sr.st.Members...)
		}
		slices.Sort(nodes)
		nodes = slices.Compact(nodes)
	}
	need := strconv.Quote(given) + ": give at least " + strconv.Itoa(MinMachinePrefix) + " characters of the machine id"
	got := machinesWithPrefix(nodes, prefix)
	if len(got) != 1 {
		return userErr("%s (a2p2 status lists machines)", need)
	}
	x, err := s.ids(ctx, nodes)
	if err != nil {
		return err
	}
	return userErr("%s; the one match is %s", need, x.agent(label, got[0]))
}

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

// machineNames is the names of the machines of room, as known here.
func (s *Surface) machineNames(ctx context.Context, room string) map[string]string {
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
	return names
}

// namedMachine reads what follows the @ of given as a machine's name. When
// exactly one member of the shared rooms has it, it returns the agent's id and,
// if room does not hold that machine, the room that does. It never routes by a
// name: machines choose their own.
func (s *Surface) namedMachine(ctx context.Context, st members.State, room, given string) (string, error) {
	label, name, _ := strings.Cut(given, "@")
	shared, err := s.usableRooms(ctx)
	if err != nil || name == "" {
		return "", err
	}
	var all, found []string
	rooms := map[string]string{}
	for _, sr := range shared {
		all = append(all, sr.st.Members...)
		names := s.machineNames(ctx, sr.info.ID)
		for _, n := range sr.st.Members {
			if strings.EqualFold(names[n], name) && !slices.Contains(found, n) {
				found = append(found, n)
				rooms[n] = sr.info.Label
			}
		}
	}
	if len(found) != 1 {
		return "", nil
	}
	x, err := s.ids(ctx, all)
	if err != nil {
		return "", err
	}
	id := x.agent(label, found[0])
	if room == s.local || !slices.Contains(st.Members, found[0]) {
		id += " in room " + display.EscapeDisplay(rooms[found[0]])
	}
	return id, nil
}
