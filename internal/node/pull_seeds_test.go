package node

import (
	"context"
	"fmt"
	"testing"

	"github.com/wallter/a2p2/internal/model/delivery"
	"github.com/wallter/a2p2/internal/store"
)

func TestRealExchangeNewcomerWhoseFrontierHeadIsWithheldDecidesOnceItArrives(t *testing.T) {
	t.Parallel()
	founders, later := pullMachines()
	h := newPullHarness(t, founders, later)
	defer func() { h.close() }()
	for _, o := range []op{
		{kind: opSend, machine: "M", agent: "alice"},
		{kind: opSend, machine: "M", agent: "bob"},
		{kind: opWithhold, machine: "M", target: 1},
		{kind: opAdmit, machine: "N"},
		{kind: opPull, machine: "N", server: "M"},
	} {
		h = h.apply(o)
	}
	s := h.sims["N"]
	first := h.pair[h.msgs[0]]
	if x := h.held(s, first); x.Reason != store.ReasonMissing || x.Record.Body() != nil {
		t.Fatalf("before the head arrives N holds #1 as %q (text %v); want missing, no text", x.Reason, x.Record.Body() != nil)
	}
	if h.px.c.undecided == 0 {
		t.Fatal("the harness did not see #1 pending a permission decision")
	}
	h.px.settle(h)
	if x := h.held(s, first); x.Reason != store.ReasonNotAdmitted || x.Record.Body() != nil {
		t.Fatalf("after settling N holds #1 as %q (text %v); want not_admitted, no text", x.Reason, x.Record.Body() != nil)
	}
	if h.px.c.resolved != 1 {
		t.Fatalf("%d pending records resolved by settling, want 1", h.px.c.resolved)
	}
}

func TestRealExchangeOfferCutByALimitOfOneMayOfferTheServerWhatItHolds(t *testing.T) {
	t.Parallel()
	founders := map[delivery.MachineID][]string{"M": {"alice", "bob"}, "P": {"pat"}, "Q": {"quinn"}}
	h := newPullHarness(t, founders, nil)
	defer func() { h.close() }()
	for _, o := range []op{
		{kind: opPull, machine: "Q", server: "P"},
		{kind: opSend, machine: "Q", agent: "quinn", ask: true},
		{kind: opSend, machine: "P", agent: "pat", to: "pat"},
		{kind: opPull, machine: "M", server: "Q", n: pullOffer},
		{kind: opPull, machine: "P", server: "M"},
		{kind: opPull, machine: "P", server: "Q", n: pullOffer | pullLimit1},
	} {
		h = h.apply(o)
	}
	if h.px.c.reoffered == 0 {
		t.Fatal("no text was offered again: the scenario no longer shows the cut offer")
	}
	for _, n := range []delivery.MachineID{"P", "Q"} {
		for _, id := range h.msgs {
			if x := h.held(h.sims[n], h.pair[id]); x.Record.Body() == nil {
				t.Fatalf("%s holds %s without text (%s)", n, h.id(h.pair[id]), x.Reason)
			}
		}
	}
}

func TestRealExchangeAgreesWithTheDeliveryModelOnTheReducedSeedScenarios(t *testing.T) {
	t.Parallel()
	for name, ops := range map[string][]op{

		"removed machine not told waits for no head": {
			{kind: opSend, machine: "M", agent: "alice"},
			{kind: opSend, machine: "M", agent: "bob", ask: true, same: true},
			{kind: opWithhold, machine: "M", target: 1},
			{kind: opAdmit, machine: "O"},
			{kind: opPull, machine: "O", server: "M", n: pullLimit1},
			{kind: opRemove, machine: "O"},
		},

		"lost page after an offer cut by a limit of one": {
			{kind: opPull, machine: "M", server: "Q", n: pullOffer | pullLimit1},
			{kind: opSend, machine: "P", agent: "pat", to: "pat"},
			{kind: opReply, machine: "P", agent: "pat", target: -1},
			{kind: opPull, machine: "M", server: "P", n: pullOffer | pullLimit1},
			{kind: opSend, machine: "Q", agent: "quinn", ask: true},
			{kind: opSend, machine: "Q", agent: "quinn", ask: true},
			{kind: opPull, machine: "M", server: "Q", n: pullOffer | pullLimit1 | pullLost},
		},

		"lost exchange that offered nothing": {
			{kind: opAdmit, machine: "O", n: 1},
			{kind: opPull, machine: "O", server: "P", n: pullOffer | pullLost},
			{kind: opSend, machine: "P", agent: "pat"},
			{kind: opPull, machine: "P", server: "O", n: pullOffer | pullLost},
		},

		"lost page asked for after learning of a newcomer": {
			{kind: opAdmit, machine: "O"},
			{kind: opSend, machine: "O", agent: "otto"},
			{kind: opPull, machine: "M", server: "O"},
			{kind: opPull, machine: "Q", server: "M", n: pullOffer | pullLost},
		},

		"offer on an observation made in a lost exchange": {
			{kind: opAdmit, machine: "O"},
			{kind: opSend, machine: "O", agent: "otto", to: "otto"},
			{kind: opSend, machine: "M", agent: "bob", ask: true},
			{kind: opPull, machine: "M", server: "O", n: pullLimit1 | pullLost},
			{kind: opPull, machine: "M", server: "O", n: pullOffer | pullLost},
		},

		"pull refused part way by a server restored to before the removal": {
			{kind: opBackup, machine: "M"},
			{kind: opAdmit, machine: "N"},
			{kind: opSend, machine: "Q", agent: "quinn", ask: true},
			{kind: opPull, machine: "Q", server: "M", n: pullOffer | pullLimit1},
			{kind: opRemove, machine: "Q"},
			{kind: opLearn, machine: "Q"},
			{kind: opRestore, machine: "M"},
			{kind: opPull, machine: "Q", server: "M"},
		},
		"the same with the offered text expired": {
			{kind: opAdmit, machine: "O"},
			{kind: opSend, machine: "O", agent: "otto", to: "otto"},
			{kind: opSend, machine: "M", agent: "bob", ask: true},
			{kind: opAdvance, n: 740},
			{kind: opPull, machine: "M", server: "O", n: pullLimit1 | pullLost},
			{kind: opPull, machine: "M", server: "O", n: pullOffer | pullLost},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			founders := map[delivery.MachineID][]string{"M": {"alice", "bob"}, "P": {"pat"}, "Q": {"quinn"}}
			later := map[delivery.MachineID][]string{"N": {"nina"}, "O": {"otto"}}
			h := newPullHarness(t, founders, later)
			defer func() { h.close() }()
			for _, o := range ops {
				h = h.apply(o)
			}
			h.px.settle(h)
		})
	}
}

func TestRealExchangeRepairsOutOfOrderOfferAfterRestore(t *testing.T) {
	t.Parallel()
	ops := []op{
		{kind: opAdmit, machine: "O", n: 1},
		{kind: opSend, machine: "O", agent: "otto", to: "otto"},
		{kind: opBackup, machine: "M"},
		{kind: opPull, machine: "M", server: "O"},
		{kind: opSend, machine: "O", agent: "otto", to: "otto"},
		{kind: opRestore, machine: "M"},
	}
	founders := map[delivery.MachineID][]string{"M": {"alice", "bob"}, "P": {"pat"}, "Q": {"quinn"}}
	later := map[delivery.MachineID][]string{"N": {"nina"}, "O": {"otto"}}
	h := newPullHarness(t, founders, later)
	defer func() { h.close() }()
	for _, o := range ops {
		h = h.apply(o)
	}
	o, m := h.sims["O"], h.sims["M"]
	o.x.offerLimit, m.x.pageLimit = 1, 1
	stats, err := o.x.Pull(t.Context(), diffRoom, m.m.ID, PullOpts{Offer: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := h.all(m)[h.pair[h.msgs[1]]]; !ok {
		t.Fatal("M lacks O's second record after the first exchange")
	}
	if stats.Offered != 2 || stats.Capped {
		t.Fatalf("expected two distinct offers and a bounded retry: %+v", stats)
	}
	if msg := replayPull(t, append(ops, op{kind: opPull, machine: "O", server: "M", n: pullOffer | pullLimit1})); msg != "" {
		t.Fatal(msg)
	}
}

func TestRealExchangeLostReplyOnlyReportsRequestedAuthors(t *testing.T) {
	t.Parallel()
	ops := []op{
		{kind: opSend, machine: "Q", agent: "quinn"},
		{kind: opAdmit, machine: "O"},
		{kind: opSend, machine: "O", agent: "otto", same: true},
		{kind: opAdvance, n: 714},
		{kind: opPull, machine: "M", server: "Q", n: pullLost},
		{kind: opPull, machine: "Q", server: "O", n: pullOffer},
		{kind: opBackup, machine: "M"},
		{kind: opPull, machine: "O", server: "P", n: pullOffer | pullLimit1},
		{kind: opPull, machine: "Q", server: "M", n: pullOffer | pullLimit1 | pullLost},
	}
	if msg := replayPull(t, ops); msg != "" {
		t.Fatal(msg)
	}
}

func TestRealExchangeAgreesWithTheDeliveryModelAtSeedsThatOnceDisagreed(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("random differential schedules at extra seeds")
	}
	runs, steps := randomPullSize()
	seeds := []uint64{1, 2, 4, 5, 6, 7, 8, 10, 11, 13, 15, 16, 17, 24}
	if raceDetector && !deepModel() {

		seeds = []uint64{1, 6, 8}
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			runRandomPulls(t, seed, runs, steps)
		})
	}
}

func TestRealExchangeLateAgentRegisteredBeforeItsFrontierArrivesReadsItsBrief(t *testing.T) {
	t.Parallel()
	founders, _ := pullMachines()
	h := newPullHarness(t, founders, map[delivery.MachineID][]string{"N": {"nina", lateAgent}})
	defer func() { h.close() }()
	for _, o := range []op{
		{kind: opSend, machine: "M", agent: "alice"},
		{kind: opSend, machine: "M", agent: "bob"},
		{kind: opPull, machine: "P", server: "M"},
		{kind: opWithhold, machine: "M", target: 1},
		{kind: opAdmit, machine: "N"},
		{kind: opSend, machine: "M", agent: "alice", to: lateAgent, toMach: "N"},
		{kind: opPull, machine: "N", server: "M"},
		{kind: opRegister, machine: "N"},
		{kind: opShow, machine: "N", agent: lateAgent},
		{kind: opPull, machine: "P", server: "M"},
		{kind: opPull, machine: "N", server: "P"},
		{kind: opShow, machine: "N", agent: lateAgent},
	} {
		h = h.apply(o)
	}
	v, err := h.sims["N"].m.Inbox(context.Background(), diffRoom, lateAgent)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Entries) != 1 || v.Entries[0].ID != h.pair[h.msgs[2]] {
		t.Fatalf("late agent's inbox %+v, want the brief %s", v.Entries, h.pair[h.msgs[2]])
	}
	if x := h.held(h.sims["N"], h.pair[h.msgs[0]]); x.Reason != store.ReasonNotAdmitted {
		t.Fatalf("N holds #0 as %q, want not_admitted", x.Reason)
	}
}
