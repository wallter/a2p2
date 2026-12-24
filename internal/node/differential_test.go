package node

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/model/delivery"
)

func alphabet() []op {
	const m = "M"
	return []op{
		{kind: opSend, machine: m, agent: "alice"},
		{kind: opSend, machine: m, agent: "bob", to: "alice", same: true},
		{kind: opSend, machine: m, agent: "alice", ask: true},
		{kind: opReply, machine: m, agent: "bob", target: -1},
		{kind: opReply, machine: m, agent: "alice", target: 0, everyone: true},
		{kind: opReplace, machine: m, agent: "alice", target: -1},
		{kind: opWithdraw, machine: m, agent: "alice", target: 0},
		{kind: opHandled, machine: m, agent: "bob", target: -1},
		{kind: opShow, machine: m, agent: "bob"},
		{kind: opSeenPart, machine: m, agent: "bob", n: 1},
		{kind: opSeenAll, machine: m, agent: "bob"},
		{kind: opPage, machine: m, agent: "bob", n: 1},
		{kind: opSeenAll, machine: m, agent: lateAgent},
		{kind: opRegister, machine: m},
		{kind: opCrash, machine: m},
		{kind: opBackup, machine: m},
		{kind: opRestore, machine: m},
		{kind: opAdvance, n: 31 * 24},
		{kind: opSkew, machine: m, n: -40 * 24},
		{kind: opInject, machine: m, n: injBadHandled, target: -1},
		{kind: opInject, machine: m, n: injReplaceReplace, target: -1},
		{kind: opInject, machine: m, n: injBadThread, target: 0},
		{kind: opLevel, machine: m, agent: "bob", n: int(delivery.Addressed)},
		{kind: opLevel, machine: m, agent: "bob", n: int(delivery.All)},
		{kind: opRead, machine: m, agent: "bob", target: -1},
	}
}

func exhaust(h *harness, ops []op, depth int) int {
	if depth == 0 {
		return 1
	}
	n := 1
	for _, o := range ops {
		c := h.clone().apply(o)
		if !c.stopped {
			n += exhaust(c, ops, depth-1)
		}
		c.close()
	}
	return n
}

func levelOp(r *rand.Rand, m delivery.MachineID, agents []string) (op, bool) {
	if r.IntN(12) != 0 {
		return op{}, false
	}
	return op{kind: opLevel, machine: m, agent: agents[r.IntN(len(agents))], n: r.IntN(3), same: true}, true
}

func pageOp(r *rand.Rand, m delivery.MachineID, agents []string) (op, bool) {
	if r.IntN(6) != 0 {
		return op{}, false
	}
	return op{kind: opPage, machine: m, agent: agents[r.IntN(len(agents))], n: 1 + r.IntN(3), same: true}, true
}

func readOp(r *rand.Rand, m delivery.MachineID, agents []string) (op, bool) {
	if r.IntN(8) != 0 {
		return op{}, false
	}
	return op{kind: opRead, machine: m, agent: agents[r.IntN(len(agents))], n: r.IntN(2), target: r.IntN(6) - 3, same: true}, true
}

func randomOp(r *rand.Rand, m delivery.MachineID, agents []string, peers []delivery.MachineID, skews []int, late bool) op {
	a := agents[r.IntN(len(agents))]
	other := agents[r.IntN(len(agents))]
	target := r.IntN(6) - 3
	same := r.IntN(6) == 0
	switch x := r.IntN(100); {
	case x < 14:
		o := op{kind: opSend, machine: m, agent: a, same: same}
		switch r.IntN(3) {
		case 0:
			o.to = other
			if late && len(peers) > 0 && r.IntN(3) == 0 {
				o.to, o.toMach = lateAgent, peers[r.IntN(len(peers))]
			}
		case 1:
			o.ask = true
		}
		return o
	case x < 24:
		o := op{kind: opReply, machine: m, agent: a, target: target, everyone: r.IntN(3) == 0, same: same}
		o.ask = o.everyone && r.IntN(2) == 0
		return o
	case x < 31:
		return op{kind: opReplace, machine: m, agent: a, target: target, same: same}
	case x < 36:
		return op{kind: opWithdraw, machine: m, agent: a, target: target, same: same}
	case x < 44:
		return op{kind: opHandled, machine: m, agent: a, target: target, same: same}
	case x < 50:
		return op{kind: opShow, machine: m, agent: a}
	case x < 56:
		return op{kind: opSeenPart, machine: m, agent: a, n: r.IntN(3)}
	case x < 66:
		return op{kind: opSeenAll, machine: m, agent: a, same: same}
	case x < 69:
		return op{kind: opCrash, machine: m}
	case x < 72:
		return op{kind: opBackup, machine: m}
	case x < 75:
		return op{kind: opRestore, machine: m}
	case x < 79:
		if len(peers) > 0 {
			return op{kind: opAdvance, n: []int{1, 6, 29*24 + 12, 30*24 - 6}[r.IntN(4)]}
		}
		return op{kind: opAdvance, n: []int{1, 5 * 24, 29 * 24, 30*24 - 3, 31 * 24}[r.IntN(5)]}
	case x < 82:
		return op{kind: opSkew, machine: m, n: skews[r.IntN(len(skews))]}
	case x < 86:
		return op{kind: opInject, machine: m, n: r.IntN(injKinds), target: target}
	case x < 89 && (len(peers) == 0 || late):
		return op{kind: opRegister, machine: m}
	}
	if len(peers) == 0 {
		return op{kind: opSeenAll, machine: m, agent: a}
	}
	return op{kind: opPull, machine: m, server: peers[r.IntN(len(peers))]}
}

func TestImplementationAgreesWithTheDeliveryModelOnEveryShortSchedule(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("exhaustive differential schedules")
	}
	start := time.Now()
	ops := alphabet()
	depth := 3
	if !fullModel() {
		depth = 2
	}
	type branchRes struct {
		n, retries, stopped int
	}
	results := make([]branchRes, len(ops))
	t.Run("branches", func(t *testing.T) {
		for i, first := range ops {
			t.Run(fmt.Sprintf("op_%02d", i), func(t *testing.T) {
				t.Parallel()
				h := newHarness(t, map[delivery.MachineID][]string{"M": {"alice", "bob", lateAgent}})
				for _, o := range []op{
					{kind: opSend, machine: "M", agent: "alice", to: "bob"},
					{kind: opSend, machine: "M", agent: "alice", to: lateAgent},
					{kind: opBackup, machine: "M"},
				} {
					h = h.apply(o)
				}
				defer h.close()
				c := h.clone().apply(first)
				var n int
				if !c.stopped {
					n = exhaust(c, ops, depth-1)
				}
				c.close()
				results[i] = branchRes{n: n, retries: h.c.retries, stopped: h.c.stopped}
			})
		}
	})
	n, retries, stopped := 1, 0, 0
	for _, r := range results {
		n += r.n
		retries += r.retries
		stopped += r.stopped
	}
	t.Logf("depth %d over %d operations: %d states checked in %v; %d writes retried for id order, %d schedules stopped",
		depth, len(ops), n, time.Since(start).Round(time.Millisecond), retries, stopped)
	if stopped > 0 {
		t.Errorf("%d schedules stopped at an id-order tie", stopped)
	}
}

var directMachines = map[delivery.MachineID][]string{"M": {"alice", "bob", lateAgent}, "P": {"pat", lateAgent}, "Q": {"quinn"}}

func TestImplementationAgreesWithTheDeliveryModelOnRandomSchedules(t *testing.T) {
	t.Parallel()
	start := time.Now()
	runs, steps := 60, 40
	if !fullModel() {
		runs = 6
	}
	if testing.Short() {
		runs = 3
	}
	s1, s2 := modelSeed(t, 20261123), uint64(20261124)
	if s1 != 20261123 {
		s2 = s1
	}
	r := rand.New(rand.NewPCG(s1, 3))
	lr := rand.New(rand.NewPCG(s2, 11))
	rr := rand.New(rand.NewPCG(s2, 17))
	pr := rand.New(rand.NewPCG(s2, 19))
	type sched struct {
		name     string
		machines map[delivery.MachineID][]string
		ops      []op
	}
	var scheds []sched
	singleAgents := []string{"alice", "bob", "carol", lateAgent}
	for i := 0; i < runs; i++ {
		var ops []op
		for j := 0; j < steps; j++ {
			ops = append(ops, randomOp(r, "M", singleAgents, nil, []int{0, 0, -40 * 24, 2 * 24}, true))
			if o, ok := levelOp(lr, "M", singleAgents); ok {
				ops = append(ops, o)
			}
			if o, ok := readOp(rr, "M", singleAgents); ok {
				ops = append(ops, o)
			}
			if o, ok := pageOp(pr, "M", singleAgents); ok {
				ops = append(ops, o)
			}
		}
		scheds = append(scheds, sched{
			name:     fmt.Sprintf("single_%d", i),
			machines: map[delivery.MachineID][]string{"M": singleAgents},
			ops:      ops,
		})
	}
	machines := directMachines
	names := []delivery.MachineID{"M", "P", "Q"}
	for i := 0; i < runs; i++ {
		var ops []op
		for j := 0; j < steps; j++ {
			m := names[r.IntN(len(names))]
			peers := slices.DeleteFunc(slices.Clone(names), func(x delivery.MachineID) bool { return x == m })
			ops = append(ops, randomOp(r, m, machines[m], peers, []int{0, -10, 10}, true))
			if o, ok := levelOp(lr, m, machines[m]); ok {
				ops = append(ops, o)
			}
			if o, ok := readOp(rr, m, machines[m]); ok {
				ops = append(ops, o)
			}
			if o, ok := pageOp(pr, m, machines[m]); ok {
				ops = append(ops, o)
			}
		}
		scheds = append(scheds, sched{
			name:     fmt.Sprintf("multi_%d", i),
			machines: machines,
			ops:      ops,
		})
	}
	// Texts that arrive after their headers, and a clock that is wrong for a
	// moment, for readers whose level decides by the text.
	cr := rand.New(rand.NewPCG(s2, 23))
	for i := 0; i < runs; i++ {
		var ops []op
		for _, m := range names {
			for _, a := range machines[m] {
				ops = append(ops, op{kind: opLevel, machine: m, agent: a, n: int(delivery.Addressed), same: true})
			}
		}
		for j := 0; j < steps; j++ {
			m := names[cr.IntN(len(names))]
			from := names[cr.IntN(len(names))]
			switch x := cr.IntN(10); {
			case x < 2:
				ops = append(ops, op{kind: opSend, machine: m, agent: machines[m][0], same: true})
			case x < 4 && m != from:
				ops = append(ops, op{kind: opPull, machine: m, server: from, n: pullNoText, same: true})
			case x < 5 && m != from:
				ops = append(ops, op{kind: opPull, machine: m, server: from, same: true})
			case x < 7:
				ops = append(ops, op{kind: opGlance, machine: m, n: []int{4 * 24, 31 * 24, -4 * 24}[cr.IntN(3)], same: true})
			default:
				peers := slices.DeleteFunc(slices.Clone(names), func(x delivery.MachineID) bool { return x == m })
				ops = append(ops, randomOp(cr, m, machines[m], peers, []int{0, -10, 10}, true))
			}
		}
		scheds = append(scheds, sched{name: fmt.Sprintf("late_%d", i), machines: machines, ops: ops})
	}
	results := make([]counts, len(scheds))
	total := 0
	for _, sc := range scheds {
		total += len(sc.ops)
	}
	t.Run("schedules", func(t *testing.T) {
		for i, sc := range scheds {
			t.Run(sc.name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t, sc.machines)
				defer func() { h.close() }()
				for _, o := range sc.ops {
					if h.stopped {
						break
					}
					h = h.apply(o)
				}
				results[i] = *h.c
				if h.c.stopped > 0 {
					t.Errorf("%d runs stopped at an id-order tie", h.c.stopped)
				}
			})
		}
	})
	var c counts
	for _, rc := range results {
		c.retries += rc.retries
		c.stopped += rc.stopped
		c.injected += rc.injected
		c.missing += rc.missing
		c.repaired += rc.repaired
		c.lateRegs += rc.lateRegs
		c.remoteBriefs += rc.remoteBriefs
	}
	t.Logf("%d runs each on one machine, on three, and on three with late texts, %d steps in %v; %d writes retried for id order, %d runs stopped; %d records injected, %d headers placed without text, %d texts repaired; on three machines %d late registrations and %d sends to another machine's agent",
		runs, total, time.Since(start).Round(time.Millisecond),
		c.retries, c.stopped, c.injected, c.missing, c.repaired, c.lateRegs, c.remoteBriefs)
}

func TestImplementationAgreesWithTheDeliveryModelOnFixedSchedules(t *testing.T) {
	t.Parallel()
	const m = "M"
	seen := func(agent string) op { return op{kind: opSeenAll, machine: m, agent: agent} }
	back := op{kind: opSkew, machine: m, n: -40 * 24}
	for name, ops := range map[string][]op{
		"single_57": {
			{kind: opSend, machine: m, agent: "carol", ask: true},
			{kind: opSend, machine: m, agent: "carol", to: "alice"},
			{kind: opSend, machine: m, agent: "alice", ask: true},
			{kind: opReply, machine: m, agent: "dave", target: -3, everyone: true},
			{kind: opReplace, machine: m, agent: "alice", target: -3},
			{kind: opAdvance, n: 31 * 24}, seen("carol"), back, seen("carol"),
		},
		"single_27": {
			{kind: opAdvance, n: 29 * 24},
			{kind: opSend, machine: m, agent: "alice", ask: true},
			{kind: opSend, machine: m, agent: "bob", ask: true},
			{kind: opAdvance, n: 30*24 - 3}, seen("carol"), seen("bob"),
			{kind: opSend, machine: m, agent: "bob", to: "bob"}, back, seen("bob"),
		},
		"four days, unconfirmed": {
			{kind: opSend, machine: m, agent: "alice"},
			{kind: opSend, machine: m, agent: "alice", to: "bob"},
			{kind: opAdvance, n: 4 * 24}, seen("bob"),
			{kind: opSkew, machine: m, n: -2 * 24}, seen("bob"), seen("bob"),
		},
		"four days, shown, then edited": {
			{kind: opSend, machine: m, agent: "alice"},
			{kind: opShow, machine: m, agent: "bob"},
			{kind: opSend, machine: m, agent: "alice", to: "bob"},
			{kind: opAdvance, n: 4 * 24}, seen("bob"),
			{kind: opSkew, machine: m, n: -2 * 24},
			{kind: opReplace, machine: m, agent: "alice", target: 0}, seen("bob"), seen("bob"), seen("carol"),
		},
		"withdrawn twice": {
			{kind: opSend, machine: m, agent: "alice"},
			{kind: opShow, machine: m, agent: "bob"}, seen("carol"),
			{kind: opWithdraw, machine: m, agent: "alice", target: 0}, seen("carol"),
			{kind: opWithdraw, machine: m, agent: "alice", target: 0}, seen("bob"), seen("bob"), seen("carol"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, map[delivery.MachineID][]string{m: {"alice", "bob", "carol", lateAgent}})
			defer func() { h.close() }()
			for _, o := range ops {
				h = h.apply(o)
			}
		})
	}
}

func TestImplementationAgreesWithTheDeliveryModelOnBodyRepairAcrossMachines(t *testing.T) {
	t.Parallel()
	h := newHarness(t, map[delivery.MachineID][]string{"M": {"alice"}, "P": {"pat"}, "Q": {"quinn"}})

	defer func() { h.close() }()
	for _, o := range []op{
		{kind: opSkew, machine: "P", n: -10},
		{kind: opSkew, machine: "Q", n: -10},
		{kind: opSend, machine: "M", agent: "alice"},
		{kind: opReplace, machine: "M", agent: "alice", target: -1},
		{kind: opPull, machine: "P", server: "M"},
		{kind: opInject, machine: "Q", n: injWithdrawReplace, target: -1},
		{kind: opAdvance, n: 30 * 24},
		{kind: opPull, machine: "Q", server: "M"},
		{kind: opShow, machine: "Q", agent: "quinn"},
		{kind: opPull, machine: "Q", server: "P"},
		{kind: opSeenAll, machine: "Q", agent: "quinn"},
		{kind: opAdvance, n: 12},
		{kind: opSeenAll, machine: "Q", agent: "quinn"},
	} {
		h = h.apply(o)
	}
	if h.c.repaired == 0 {
		t.Fatal("no text was repaired")
	}
	var waited bool
	for _, l := range h.log {
		waited = waited || strings.Contains(l, "Q/quinn show")
	}
	if !waited {
		t.Fatal("schedule did not run")
	}
}
