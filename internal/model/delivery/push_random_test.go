package delivery

import (
	"fmt"
	"math/rand"
	"testing"
)

// The random schedules of props_test.go with pushes (push.go) and with a
// machine that sends wrong, missing, repeated and reordered data. The properties are the same ones.

const (
	opWait opKind = 100 + iota
	opAnswer
	opAnswerLost
	opAnswerCut
	opHostile
	opHonest
	opBurst
	opPullWait
)

type pushes struct {
	*harness
	open   bool // some machines may turn hostile
	rng    *rand.Rand
	waits  map[[2]MachineID]*waiting
	order  [][2]MachineID
	pushes map[string]int
	stats  map[string]int
}

func newPushes(hostile bool, seed int64, skews [3]Time, adv Time, out int) *pushes {
	h := newHarness(skews, adv, out)
	h.hostile = map[MachineID]bool{}
	x := &pushes{harness: h, open: hostile, rng: rand.New(rand.NewSource(seed)), waits: map[[2]MachineID]*waiting{},
		pushes: map[string]int{}, stats: map[string]int{}}
	h.w.tamperPage = func(server MachineID, items []wire) []wire {
		if !h.hostile[server] {
			return items
		}
		return x.spoil(items)
	}
	return x
}

// spoil is what a machine that holds no other machine's key can do to a page.
func (x *pushes) spoil(items []wire) []wire {
	out := append([]wire(nil), items...)
	for n := 1 + x.rng.Intn(3); n > 0 && len(out) > 0; n-- {
		i, j := x.rng.Intn(len(out)), x.rng.Intn(len(out))
		x.stats["spoiled"]++
		switch x.rng.Intn(8) {
		case 0:
			out = append(out[:i:i], out[i+1:]...)
		case 1:
			out = append(out[:i:i], append([]wire{out[j]}, out[i:]...)...)
		case 2:
			out[i], out[j] = out[j], out[i]
		case 3:
			r := *out[i].rec
			r.Agent = "forged"
			out[i].rec = &r
		case 4:
			r := *out[i].rec
			r.Agent = "forged"
			r.ID = r.computeID()
			out[i].rec = &r
		case 5:
			r := *out[i].rec
			r.Sig = out[j].rec.Sig
			out[i].rec = &r
		case 6:
			out = out[:i]
		case 7:
			out[i].body, out[i].hasBody = "other", true
		}
	}
	return out
}

func (x *pushes) step(o op) {
	h, w := x.harness, x.w
	if o.k < opWait {
		switch o.k {
		case opRestore, opDiskLost:
			x.pushes = map[string]int{}
		}
		if a, b := h.ids[o.a], h.ids[o.b]; pair(o.k) && o.k != opSendTo && (h.hostile[a] || h.hostile[b]) {
			x.stats["hostile"]++
		}
		h.step(o)
		x.invariants()
		return
	}
	a, b := h.ids[o.a], h.ids[o.b]
	if a == "" || b == "" {
		return
	}
	key := [2]MachineID{a, b}
	if o.k == opBurst {
		for i := 0; i < 4; i++ {
			h.step(op{opSendTo, o.a, o.b})
		}
		return
	}
	if o.k == opPullWait { // the second pull may change nothing, which a machine without history needs to be pushed to
		x.step(op{opPull, o.a, o.b})
		x.step(op{opPull, o.a, o.b})
		o.k = opWait
	}
	w.Tick++
	switch o.k {
	case opWait:
		if q, err := w.Wait(a, b); err == nil {
			if x.waits[key] == nil {
				x.order = append(x.order, key)
			}
			x.waits[key] = q
		}
	case opAnswer, opAnswerLost, opAnswerCut:
		if len(x.order) == 0 {
			break
		}
		i := (4*o.a + o.b) % len(x.order)
		key = x.order[i]
		a, b = key[0], key[1]
		q := x.waits[key]
		x.order = append(x.order[:i:i], x.order[i+1:]...)
		delete(x.waits, key)
		limit := 0
		if o.k == opAnswerCut {
			limit = 1
		}
		r, err := w.Answer(q, limit, o.k == opAnswerLost)
		x.answered(a, b, r, err)
	case opHostile:
		if x.open {
			h.hostile[a] = true
		}
	case opHonest:
		h.hostile = map[MachineID]bool{}
	}
	h.record()
	h.check()
	x.invariants()
}

func (x *pushes) answered(p, s MachineID, r PushResult, err error) {
	h := x.harness
	for _, id := range r.Pushed {
		k := fmt.Sprintf("%s>%s:%s", s, p, id)
		if x.pushes[k]++; x.pushes[k] > 1 && !h.hostile[s] {
			h.fail("push: %s sent %s the record %s twice", s, p, id)
		}
	}
	if err != nil {
		return
	}
	h.exchanged(p, s, r.PullResult)
	switch {
	case r.Plain:
		x.stats["plain"]++
	case r.Closed:
		x.stats["closed"]++
		if ms, mp := x.w.Machine(s), x.w.Machine(p); len(x.w.page(ms, p, mp.summary(), mp.takes())) != 0 {
			h.fail("push: %s ended a wait as equal with %s and still had records for it", p, s)
		}
	default:
		x.stats["open"]++
	}
	x.stats["pushed"] += len(r.Pushed)
}

// invariants: no machine holds anything that its author did not write.
func (x *pushes) invariants() {
	h, w := x.harness, x.w
	for _, id := range w.order {
		m := w.Machine(id)
		if m.Gone {
			continue
		}
		for rid, r := range m.st.recs {
			if h.recs[rid] == nil || r.rec.computeID() != rid {
				h.fail("authorship: %s holds %s, which its author did not write", id, rid)
			}
		}
	}
}

func (x *pushes) settle() {
	x.hostile = map[MachineID]bool{}
	x.w.tamperPage = nil
	x.quiesce()
	x.invariants()
}

func runPushes(hostile bool, seed int64, skews [3]Time, ops []op, out int, total map[string]int) error {
	x := newPushes(hostile, seed, skews, 10*Day, out)
	for i, p := range ops {
		x.step(p)
		if x.err != nil {
			return fmt.Errorf("after step %d of %v: %w", i+1, ops[:i+1], x.err)
		}
	}
	x.settle()
	if x.err != nil {
		return fmt.Errorf("at quiescence after %v: %w", ops, x.err)
	}
	for k, n := range x.stats {
		total[k] += n
	}
	return nil
}

func pushBag() []op {
	var bag []op
	add := func(n int, o op) {
		for ; n > 0; n-- {
			bag = append(bag, o)
		}
	}
	ops := alphabet(4)
	for a := 0; a < 4; a++ {
		ops = append(ops, op{k: opDiskLost, a: a})
		add(1, op{k: opHostile, a: a})
		for b := 0; b < 4; b++ {
			if a != b {
				add(2, op{opWait, a, b})
				add(6, op{opPullWait, a, b})
				add(6, op{opAnswer, a, b})
				add(1, op{opAnswerLost, a, b})
				add(2, op{opAnswerCut, a, b})
				add(2, op{opBurst, a, b})
			}
		}
	}
	add(2, op{k: opHonest})
	for _, o := range ops {
		switch o.k {
		case opDiskLost, opRestore, opAdvance, opSkew, opAdmit, opRemove, opVoid:
			add(1, o)
		case opPull, opRead:
			add(6, o)
		case opSendTo:
			add(12, o)
		default:
			add(2, o)
		}
	}
	return bag
}

func randomPushes(rng *rand.Rand, bag []op, steps int) (skews [3]Time, ops []op) {
	set := []Time{0, Day, -Day, 3 * Hour}
	for i := range skews {
		skews[i] = set[rng.Intn(len(set))]
	}
	for i := 0; i < steps; i++ {
		ops = append(ops, bag[rng.Intn(len(bag))])
	}
	return skews, ops
}

func TestRandomSchedulesKeepTheDeliveryPropertiesWithPush(t *testing.T) {
	t.Parallel()
	for _, hostile := range []bool{false, true} {
		t.Run(fmt.Sprintf("hostile=%v", hostile), func(t *testing.T) {
			t.Parallel()
			runs, steps := 400, 60
			if deep() {
				runs, steps = 10000, 100
			}
			rng, bag, total := rand.New(rand.NewSource(20261224)), pushBag(), map[string]int{}
			for i := 0; i < runs; i++ {
				out := -1
				if i%2 == 1 {
					out = 2
				}
				skews, ops := randomPushes(rng, bag, steps)
				err := runPushes(hostile, int64(i), skews, ops, out, total)
				if err == nil {
					continue
				}
				for again := true; again; {
					again = false
					for j := range ops {
						try := append(append([]op(nil), ops[:j]...), ops[j+1:]...)
						if runPushes(hostile, int64(i), skews, try, out, map[string]int{}) != nil {
							ops, again = try, true
							break
						}
					}
				}
				t.Fatalf("run %d skews %v out %d: %v\nsmallest: %v", i, skews, out, err,
					runPushes(hostile, int64(i), skews, ops, out, map[string]int{}))
			}
			t.Logf("%d schedules of %d steps: %v", runs, steps, total)
			if total["pushed"] == 0 || total["closed"] == 0 || hostile && total["spoiled"] == 0 {
				t.Fatalf("the schedules did not exercise the rules: %v", total)
			}
		})
	}
}
