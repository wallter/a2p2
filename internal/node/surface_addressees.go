package node

// Whom a message is for: the room's members, the parents of a reply, and the names an addressee may be given by.

import (
	"cmp"
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

// participants is whom a reply to parent addresses by default from the
// reply tool: the parent's author first, then every agent of a current
// member that has posted in the parent's thread as held here, newest post
// first, without the sender and without repeats, at most core.MaxTo; it
// also returns how many the limit left out. An empty list (the sender
// alone posted) leaves the record's own default, the parent's author.
func (s *Surface) participants(ctx context.Context, room, sender, parent string) ([]core.Addressee, int, error) {
	st, err := s.r.State(room)
	if err != nil {
		return nil, 0, err
	}
	member := map[string]bool{}
	for _, m := range st.Members {
		member[m] = true
	}
	var hs []store.Held
	var p store.Held
	err = s.m.st.View(ctx, func(rd *store.Reader) error {
		var ok bool
		if p, ok, err = rd.Record(room, parent); err != nil || !ok {
			return err
		}
		root := p.Record.Fields().Thread
		if root == "" {
			root = parent
		}
		hs, err = rd.ByThread(room, root)
		return err
	})
	if err != nil || p.Record == nil {
		return nil, 0, err // an unknown parent is refused by Send
	}
	sort.SliceStable(hs, func(i, j int) bool { return hs[i].Record.Fields().Created.After(hs[j].Record.Fields().Created) })
	self := core.Addressee{Node: s.m.ID, Agent: sender}
	seen := map[core.Addressee]bool{self: true}
	var out []core.Addressee
	omitted := 0
	add := func(r *core.Record, always bool) {
		a := core.Addressee{Node: r.Author(), Agent: r.Fields().Agent}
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
	add(p.Record, true) // as a plain reply would address it
	for _, h := range hs {
		add(h.Record, false)
	}
	return out, omitted, nil
}

// maxGivenTo bounds the names a send may give before any is looked up: an
// agent may name one addressee in more than one way (a short name and its
// full id), so twice the limit on the agents themselves (core.MaxTo).
const maxGivenTo = 2 * core.MaxTo

// addressees resolves agent ids (label@short node) against the room's
// current members. The limit is on the agents named, each counted once
// however it was written.
func (s *Surface) addressees(ctx context.Context, room string, to []string) ([]core.Addressee, error) {
	st, err := s.r.State(room)
	if err != nil {
		return nil, err
	}
	var out []core.Addressee
	given := map[string]bool{}
	// adminNames is read at most once per call, only when a name given after
	// the @ is not a machine id prefix.
	var admins map[string]string
	adminNames := func() map[string]string {
		if admins == nil {
			admins, _ = s.m.st.AdminNames(ctx)
			if admins == nil {
				admins = map[string]string{}
			}
		}
		return admins
	}
	for _, a := range to {
		if given[a] {
			continue
		}
		given[a] = true
		if len(given) > maxGivenTo { // before anything is looked up for it
			return nil, tooManyTo()
		}
		if a == Everyone {
			return nil, userErr("everyone is the only addressee when given")
		}
		if a == HumanLabel { // the person at this machine, by its full key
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
		if !ok || !core.ValidLabel(l) || node == "" {
			return nil, userErr("%q is not an agent id (label@machine, as peers and a2p2 status list them; or human, or everyone)", a)
		}
		if len(node) >= 8 { // long enough to be a machine id prefix
			var got []string
			for _, m := range st.Members {
				if strings.HasPrefix(m, node) {
					got = append(got, m)
				}
			}
			if len(got) > 1 {
				return nil, userErr("%q names %d machines in this room that share that short id: use the full id peers lists", a, len(got))
			}
			if len(got) == 1 {
				out = append(out, core.Addressee{Node: got[0], Agent: l})
				continue
			}
		}
		// No machine's id starts with that, so the part after the @ may be
		// the machine's name, as room list and status show it.
		one, err := s.machineNamed(ctx, st, room, l, a, node, adminNames)
		if err != nil {
			return nil, err
		}
		out = append(out, one)
	}
	slices.SortFunc(out, func(a, b core.Addressee) int {
		return cmp.Or(strings.Compare(a.Node, b.Node), strings.Compare(a.Agent, b.Agent))
	})
	if out = slices.Compact(out); len(out) > core.MaxTo {
		return nil, tooManyTo()
	}
	return out, nil
}

// tooManyTo refuses a send that names more agents than a message may.
func tooManyTo() error {
	return userErr("a message names at most %d agents; use everyone to reach the whole room", core.MaxTo)
}

// agentNamed is the one agent with this label that room knows: registered
// on this machine, or seen writing there from a member's (D108). With two
// the sender must say which.
func (s *Surface) agentNamed(ctx context.Context, st members.State, room, label string) (core.Addressee, error) {
	agents, err := s.m.st.Agents(ctx)
	if err != nil {
		return core.Addressee{}, err
	}
	var nodes []string
	if slices.ContainsFunc(agents, func(a store.Agent) bool { return a.Label == label }) {
		nodes = append(nodes, s.m.ID)
	}
	if err := s.m.st.View(ctx, func(rd *store.Reader) error {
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
		return core.Addressee{}, userErr("no agent %q is known in this room; peers (a2p2 status) lists them", label)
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

// machineNamed is the one member machine of room whose name is name,
// matched exactly as room list and status show names. The names are what
// the room's log records for its members (a grant entry carries the name of
// the machine it admits), this machine's own name, and the preview of a
// join, which is the only
// place a room joined by invite names its creator in the joiner's log
// (named(), surface_status.go). Several machines carry the name and the
// sender must say which; none does and the machines of the room are listed
// so the name meant can be seen.
func (s *Surface) machineNamed(ctx context.Context, st members.State, room, label, given, name string, adminNames func() map[string]string) (core.Addressee, error) {
	var nodes []string
	matches := func(n, nm string) {
		if nm == name && slices.Contains(st.Members, n) && !slices.Contains(nodes, n) {
			nodes = append(nodes, n)
		}
	}
	for _, m := range s.r.memberNames(room) {
		matches(m.Node, m.Name)
	}
	matches(s.m.ID, s.name)
	// The previews too, always: room list shows their names beside the
	// log's, so a name both carry is two machines and is refused.
	for n, nm := range adminNames() {
		matches(n, nm)
	}
	switch len(nodes) {
	case 1:
		return core.Addressee{Node: nodes[0], Agent: label}, nil
	case 0:
		return core.Addressee{}, s.noMachineNamed(ctx, st, room, given, adminNames)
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

// noMachineNamed refuses a name no machine of the room carries, listing the
// machines of the room as their name and id, so the name meant can be seen
// and retyped. The names are shown as room list and status show them
// (named()).
func (s *Surface) noMachineNamed(ctx context.Context, st members.State, room, given string, adminNames func() map[string]string) error {
	names := map[string]string{}
	for _, m := range s.r.memberNames(room) {
		if m.Name != "" {
			names[m.Node] = m.Name
		}
	}
	if names[s.m.ID] == "" && s.name != "" {
		names[s.m.ID] = s.name
	}
	for n, nm := range adminNames() {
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
	return userErr("%q names no machine of this room; its machines are: %s", given, strings.Join(shown, ", "))
}
