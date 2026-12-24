package delivery

import (
	"fmt"
	"math/rand"
	"os"
	"sync/atomic"
	"testing"
)

func runSchedule(skews [3]Time, adv Time, ops []op, outSlot int) error {
	h := newHarness(skews, adv, outSlot)
	for i, o := range ops {
		h.step(o)
		if h.err != nil {
			return fmt.Errorf("after step %d of %v: %w", i+1, ops, h.err)
		}
	}
	h.quiesce()
	if h.err != nil {
		return fmt.Errorf("at quiescence after %v: %w", ops, h.err)
	}
	return nil
}

func alphabet(n int) []op {
	var ops []op
	for a := 0; a < n; a++ {
		for b := 0; b < n; b++ {
			if a != b {
				ops = append(ops, op{opSendTo, a, b}, op{opPull, a, b}, op{opPullLost, a, b}, op{opPullLimit1, a, b},
					op{opOffer, a, b}, op{opHold, a, b}, op{opRemove, a, b}, op{opVoid, a, b})
			}
		}
		for _, k := range []opKind{opSendAll, opToggle, opCrash, opRead, opPartialRead, opPeekCrash,
			opHandle, opSkew, opRestore, opWithdraw, opBackup, opReplace, opWithhold, opLearn} {
			ops = append(ops, op{k: k, a: a})
		}
		if a < 3 {
			ops = append(ops, op{k: opAdmit, a: a}, op{k: opAdmit, a: a, b: 1})
		}
	}
	return append(ops, op{k: opAdvance}, op{k: opRelease})
}

func deep() bool { return os.Getenv("A2P2_MODEL_DEEP") == "1" }

var seeds = [][]op{
	nil,
	{{opSendTo, 0, 2}, {opBackup, 0, 0}, {opSendTo, 0, 2}, {opPull, 1, 0}},
	{{opSendTo, 0, 2}, {opPull, 2, 0}, {opRead, 2, 0}, {opBackup, 2, 0}},
	{{opSendTo, 0, 2}, {opPull, 2, 0}, {opAdmit, 2, 0}, {opSendTo, 2, 0}, {opPull, 3, 2}},

	{{opSendTo, 0, 2}, {opPull, 1, 0}, {opAdmit, 2, 0}, {opLearn, 0, 0}, {opOffer, 3, 2}, {opRemove, 0, 1}},
}

func TestEverySmallScheduleKeepsTheDeliveryProperties(t *testing.T) {
	t.Parallel()
	full := alphabet(4)
	for a := 0; a < 4; a++ {
		full = append(full, op{k: opDiskLost, a: a})
	}
	var member []op
	for _, o := range full {
		if o.k >= opOffer {
			member = append(member, o)
		}
	}
	var count atomic.Int64
	var rec func(t *testing.T, prefix []op, levels [][]op, out int)
	rec = func(t *testing.T, prefix []op, levels [][]op, out int) {
		if t.Failed() {
			return
		}
		count.Add(1)
		if err := runSchedule([3]Time{0, 0, 0}, 16*Day, prefix, out); err != nil {
			t.Fatalf("outbound-only slot %d: %v", out, err)
		}
		if len(levels) == 0 {
			return
		}
		for _, o := range levels[0] {
			rec(t, append(append([]op(nil), prefix...), o), levels[1:], out)
		}
	}
	t.Run("seeds", func(t *testing.T) {
		for i, s := range seeds {
			levels := [][]op{full}
			switch {
			case deep() && (i == 0 || i == 3):
				levels = [][]op{full, full, member}
			case deep():
				levels = [][]op{full, full}
			case i == 3:
				levels = [][]op{full, member}
			}
			t.Run(fmt.Sprint(i), func(t *testing.T) {
				t.Parallel()
				if len(levels) >= 2 {
					rec(t, s, nil, -1)
					for k, o := range levels[0] {
						prefix := append(append([]op(nil), s...), o)
						t.Run(fmt.Sprint(k), func(t *testing.T) {
							t.Parallel()
							rec(t, prefix, levels[1:], -1)
						})
					}
				} else {
					rec(t, s, levels, -1)
				}
				rec(t, s, [][]op{full}, 2)
			})
		}
	})
	t.Logf("%d schedules, alphabet %d (%d membership)", count.Load(), len(full), len(member))
}

func TestRandomSchedulesKeepTheDeliveryProperties(t *testing.T) {
	t.Parallel()
	runs, steps := 1000, 40
	if deep() {
		runs, steps = 20000, 80
	}
	seed := int64(20261123)
	rng := rand.New(rand.NewSource(seed))
	ops := alphabet(4)
	for a := 0; a < 4; a++ {
		ops = append(ops, op{k: opDiskLost, a: a})
	}
	weights := func(o op) int {
		switch o.k {
		case opDiskLost, opRestore, opAdvance, opSkew, opAdmit, opRemove, opVoid:
			return 1
		case opPull, opSendTo, opRead:
			return 6
		}
		return 2
	}
	var bag []op
	for _, o := range ops {
		for i := 0; i < weights(o); i++ {
			bag = append(bag, o)
		}
	}
	skewSet := []Time{0, Day, -Day, 3 * Hour}
	for run := 0; run < runs; run++ {
		out := -1
		if run%2 == 1 {
			out = 2
		}
		var skews [3]Time
		for i := range skews {
			skews[i] = skewSet[rng.Intn(len(skewSet))]
		}
		var sched []op
		for i := 0; i < steps; i++ {
			sched = append(sched, bag[rng.Intn(len(bag))])
		}
		if err := runSchedule(skews, 10*Day, sched, out); err != nil {
			small := shrink(skews, 10*Day, sched, out)
			t.Fatalf("seed %d run %d skews %v outbound-only slot %d: %v\nsmallest failing schedule: %v\n%v",
				seed, run, skews, out, err, small, runSchedule(skews, 10*Day, small, out))
		}
	}
}

func shrink(skews [3]Time, adv Time, ops []op, out int) []op {
	for again := true; again; {
		again = false
		for i := range ops {
			try := append(append([]op(nil), ops[:i]...), ops[i+1:]...)
			if runSchedule(skews, adv, try, out) != nil {
				ops, again = try, true
				break
			}
		}
	}
	return ops
}
