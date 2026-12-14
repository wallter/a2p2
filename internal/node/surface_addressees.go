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
// however it was written; the names given are bounded first (maxGivenTo).
func (s *Surface) addressees(ctx context.Context, room string, to []string) ([]core.Addressee, error) {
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
		if len(given) > maxGivenTo { // before anything is looked up for it
			return nil, userErr("a message's to gives at most %d names; write each agent once", maxGivenTo)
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
		if !ok || !core.ValidLabel(l) || len(node) < minMachinePrefix {
			if ok && core.ValidLabel(l) {
				// a machine's name is chosen by that machine: it never
				// routes a message; its id does
				return nil, s.noMachine(ctx, st, room, a)
			}
			return nil, userErr("%q is not an agent id (label@machine, as peers and a2p2 status list them; or human, or everyone)", a)
		}
		got := machinesWithPrefix(st.Members, node)
		if len(got) > 1 {
			return nil, ambiguousMachine(a, len(got))
		}
		if len(got) != 1 {
			return nil, s.noMachine(ctx, st, room, a)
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

// tooManyTo refuses a send that names more agents than a message may.
func tooManyTo() error {
	return userErr("a message names at most %d agents; use everyone to reach the whole room", core.MaxTo)
}

// agentNamed is the one agent with this label that room knows: registered
// on this machine, or seen writing there from a member's (D108). With two
// the sender must say which. In the local room, which holds only this
// machine's agents, a plain label can only mean one of them, registered or
// not yet: the message is held until it registers (D73, D108). A label that
// registers under another form (core.CleanLabel) and the person's keep the
// resolution below.
func (s *Surface) agentNamed(ctx context.Context, st members.State, room, label string) (core.Addressee, error) {
	if room == s.local && !IsPerson(label) && core.CleanLabel(label) == label {
		return core.Addressee{Node: s.m.ID, Agent: label}, nil
	}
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

// noMachine refuses an addressee whose part after the @ is no machine id of
// the room, listing the room's machines as their name and id, so the id
// meant can be copied. Names are shown as room list and status show them
// (named()), and only shown: a machine chooses its own name, so a name
// never routes a message.
func (s *Surface) noMachine(ctx context.Context, st members.State, room, given string) error {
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
	return userErr("%q names no machine of this room; write label@ID with one of its machines: %s", given, strings.Join(shown, ", "))
}

// minMachinePrefix is the fewest characters of a machine id that name it in
// label@machine, for --to and for --from alike.
const minMachinePrefix = 8

// machinesWithPrefix is the members whose id starts with prefix.
func machinesWithPrefix(members []string, prefix string) []string {
	var got []string
	for _, m := range members {
		if strings.HasPrefix(m, prefix) {
			got = append(got, m)
		}
	}
	return got
}

// ambiguousMachine refuses a label@machine whose machine part starts n > 1 ids.
func ambiguousMachine(given string, n int) error {
	return userErr("%q names %d machines in this room that share that short id: use the full id peers lists", given, n)
}
