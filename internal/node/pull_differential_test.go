package node

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/model/delivery"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

const (
	opSleep opKind = opMore + iota
	opWake
	opAdmit
	opRemove
	opWithhold
	opLearn
)

const (
	pullOffer = 1 << iota
	pullLimit1
	pullLost
	pullNoText // the simple harness only
)

func deepModel() bool { return os.Getenv("A2P2_MODEL_DEEP") == "1" }

// fullModel picks the full bounds of the delivery-model tests, which make
// model sets; without it they use small ones. A2P2_MODEL_DEEP goes further.
func fullModel() bool { return os.Getenv("A2P2_MODEL_FULL") == "1" || deepModel() }

func modelSeed(t testing.TB, def uint64) uint64 {
	v := os.Getenv("A2P2_MODEL_SEED")
	if v == "" {
		return def
	}
	s, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		t.Fatalf("A2P2_MODEL_SEED=%q: %v", v, err)
	}
	t.Logf("seed %d", s)
	return s
}

func pullFlags(n int) string {
	var out []string
	if n&pullOffer != 0 {
		out = append(out, "offer")
	}
	if n&pullLimit1 != 0 {
		out = append(out, "limit 1")
	}
	if n&pullLost != 0 {
		out = append(out, "response lost")
	}
	if n&pullNoText != 0 {
		out = append(out, "headers only")
	}
	if len(out) == 0 {
		return ""
	}
	return " (" + strings.Join(out, ", ") + ")"
}

func (o op) moreString() string {
	switch o.kind {
	case opSleep:
		return fmt.Sprintf("%s sleeps", o.machine)
	case opWake:
		return fmt.Sprintf("%s wakes", o.machine)
	case opAdmit:
		return fmt.Sprintf("admit %s history=%v", o.machine, o.n == 1)
	case opRemove:
		return fmt.Sprintf("remove %s", o.machine)
	case opWithhold:
		return fmt.Sprintf("%s withholds #%d", o.machine, o.target)
	case opLearn:
		return fmt.Sprintf("%s is handed the admin's log", o.machine)
	}
	return "?"
}

type pxChange struct {
	add     bool
	machine delivery.MachineID
}

type pxCounts struct {
	pulls, failed, lost, removedServer, modelPulls, requests, copies, texts, repaired, undecided, uncompared, same int
	offerDropped, seenSame, seenSkipped, reoffered, resent, resolved, unreachable                                  int
}

type pxState struct {
	net       *memNet
	admin     delivery.MachineID
	keys      map[delivery.MachineID]*core.PrivateKey
	later     map[delivery.MachineID][]string
	create    []byte
	changes   []pxChange
	known     map[delivery.MachineID]int
	asleep    map[delivery.MachineID]bool
	noInbound map[delivery.MachineID]bool
	withhold  map[delivery.MachineID]map[string]bool
	skews     map[delivery.MachineID][]skewChange

	partial map[[2]delivery.MachineID]bool

	lostAfter map[[2]delivery.MachineID]bool

	gapsUnknown   map[delivery.MachineID]bool
	c             *pxCounts
	detailAuthors map[delivery.MachineID]bool
	offers        int

	pageSubset bool
}

func (p *pxState) knownGaps(h *harness, mw, iw []string) []string {
	stream := func(w string) string { return strings.SplitN(w, " known=", 2)[0] }
	got := map[string]bool{}
	for _, w := range iw {
		if strings.Contains(w, " gap ") {
			got[stream(w)] = true
		}
	}
	var out []string
	for _, w := range mw {
		if strings.Contains(w, " gap ") && !slices.Contains(iw, w) {
			p.c.uncompared++
			if got[stream(w)] {

				for _, x := range iw {
					if stream(x) == stream(w) {
						out = append(out, x)
					}
				}
			}
			continue
		}
		out = append(out, w)
	}
	sort.Strings(out)
	return out
}

type skewChange struct{ at, skew delivery.Time }

func (h *harness) skewAt(m delivery.MachineID, t delivery.Time) delivery.Time {
	if h.px == nil {
		return 0
	}
	var s delivery.Time
	for _, c := range h.px.skews[m] {
		if c.at <= t {
			s = c.skew
		}
	}
	return s
}

type pxBackup struct {
	known            int
	partial, lostAft map[delivery.MachineID]bool
}

func (p *pxState) clone() *pxState {
	c := *p
	c.net = newMemNet()
	c.changes = slices.Clone(p.changes)
	c.known, c.asleep, c.noInbound = cloneMap(p.known), cloneMap(p.asleep), cloneMap(p.noInbound)
	c.partial, c.lostAfter = cloneMap(p.partial), cloneMap(p.lostAfter)
	c.gapsUnknown = cloneMap(p.gapsUnknown)
	c.skews = map[delivery.MachineID][]skewChange{}
	for k, v := range p.skews {
		c.skews[k] = slices.Clone(v)
	}
	c.withhold = map[delivery.MachineID]map[string]bool{}
	for k, v := range p.withhold {
		c.withhold[k] = cloneMap(v)
	}
	return &c
}

func (p *pxState) backup(m delivery.MachineID) *pxBackup {
	b := &pxBackup{known: p.known[m], partial: map[delivery.MachineID]bool{}, lostAft: map[delivery.MachineID]bool{}}
	for k := range p.partial {
		if k[0] == m {
			b.partial[k[1]] = true
		}
	}
	for k := range p.lostAfter {
		if k[0] == m {
			b.lostAft[k[1]] = true
		}
	}
	return b
}

func (p *pxState) restore(m delivery.MachineID, b *pxBackup) {
	p.known[m] = b.known
	for _, f := range []struct {
		flags map[[2]delivery.MachineID]bool
		saved map[delivery.MachineID]bool
	}{{p.partial, b.partial}, {p.lostAfter, b.lostAft}} {
		for k := range f.flags {
			if k[0] == m {
				delete(f.flags, k)
			}
		}
		for peer := range f.saved {
			f.flags[[2]delivery.MachineID{m, peer}] = true
		}
	}
}

func (p *pxState) open(h *harness, s *sim) {
	r, err := OpenRooms(context.Background(), s.m)
	if err != nil {
		h.t.Fatal(err)
	}
	s.r = r
	s.x = NewExchange(r, p.net.link(s.m.ID), ExchangeOpts{})
	name := s.name
	s.x.withhold = func(id string) bool { return p.withhold[name][id] }
	p.net.attach(s.m.ID, s.x)
}

func (p *pxState) skip(h *harness, o op) bool {
	switch o.kind {
	case opAdvance, opPull, opWake, opAdmit:
		return false
	}
	return p.asleep[o.machine] || h.sims[o.machine] == nil
}

func (p *pxState) members(k int) map[delivery.MachineID]bool {
	out := map[delivery.MachineID]bool{}
	for _, c := range p.changes[:k] {
		out[c.machine] = c.add
	}
	return out
}

func newPullHarness(t testing.TB, founders, later map[delivery.MachineID][]string) *harness {
	h := &harness{t: t, w: delivery.NewWorld(), sims: map[delivery.MachineID]*sim{},
		label: map[string]string{}, pair: map[delivery.RecordID]string{}, implPair: map[string]delivery.RecordID{},
		nodes: map[string]delivery.MachineID{}, shown: map[agentKey]listing{}, injected: map[string]bool{},
		c: &counts{}}
	p := &pxState{net: newMemNet(), keys: map[delivery.MachineID]*core.PrivateKey{}, later: later,
		known: map[delivery.MachineID]int{}, asleep: map[delivery.MachineID]bool{}, noInbound: map[delivery.MachineID]bool{},
		withhold: map[delivery.MachineID]map[string]bool{}, skews: map[delivery.MachineID][]skewChange{},
		partial: map[[2]delivery.MachineID]bool{}, lostAfter: map[[2]delivery.MachineID]bool{}, gapsUnknown: map[delivery.MachineID]bool{}, c: &pxCounts{}}
	h.px = p
	var names, fs []delivery.MachineID
	for n := range founders {
		names, fs = append(names, n), append(fs, n)
	}
	for n := range later {
		names = append(names, n)
	}
	slices.Sort(names)
	slices.Sort(fs)
	for i, k := range keys(names) {
		p.keys[names[i]] = k
	}
	p.admin = fs[0]
	ctx := context.Background()
	for _, n := range fs {
		h.w.AddMachine(n, founders[n]...)
		h.addSim(n, founders[n])
		p.changes = append(p.changes, pxChange{add: true, machine: n})
	}
	e, err := core.NewEntry(p.keys[p.admin], core.EntryFields{Room: diffRoom, Seq: 1, Kind: core.EntryCreate,
		Label: "team", Created: diffBase})
	if err != nil {
		t.Fatal(err)
	}
	p.create = e.Wire()
	for _, n := range fs {
		if _, err := h.sims[n].r.PinRoom(ctx, p.create); err != nil {
			t.Fatal(err)
		}
	}
	adm := h.sims[p.admin]
	for _, n := range fs[1:] {
		h.change(Change{Kind: core.EntryAdd, Target: h.sims[n].m.ID, Name: strings.ToLower(string(n)), History: true})
	}
	h.handLog(fs...)
	for _, n := range fs {
		p.known[n] = len(p.changes)
	}
	_ = adm
	return h
}

func (h *harness) addSim(n delivery.MachineID, agents []string) *sim {
	s := &sim{name: n, key: h.px.keys[n], path: filepath.Join(h.t.TempDir(), "a2p2.db")}
	st, err := store.OpenTest(s.path)
	if err != nil {
		h.t.Fatal(err)
	}
	s.st = st
	h.start(s, nil)
	for _, a := range agents {
		if _, err := s.m.Register(context.Background(), a); err != nil {
			h.t.Fatal(err)
		}
		if _, err := s.m.SetLevels(context.Background(), nil, a, store.LevelAll); err != nil {
			h.t.Fatal(err)
		}
		s.agents = append(s.agents, a)
	}
	h.nodes[s.m.ID] = n
	h.sims[n] = s
	h.order = append(h.order, n)
	return s
}

func (h *harness) change(c Change) {
	h.t.Helper()
	r := h.sims[h.px.admin].r

	r.mu.Lock()
	if rl := r.rooms[diffRoom]; rl != nil {
		rl.pulled = true
	}
	r.mu.Unlock()
	q, err := proposeAnyKnown(r, context.Background(), diffRoom, c)
	if err != nil {
		h.fail("propose %+v: %v", c, err)
	}
	cf, err := r.Confirm(context.Background(), q.ID, true, ConfirmOpts{})
	if err != nil || cf.State != store.RequestApproved {
		h.fail("confirm: %+v %v", cf, err)
	}
}

func (h *harness) handLog(to ...delivery.MachineID) {
	ws, err := h.sims[h.px.admin].r.Offer(diffRoom)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, n := range to {
		if n == h.px.admin {
			continue
		}
		if _, err := h.sims[n].r.Receive(context.Background(), diffRoom, 0, ws...); err != nil {
			h.fail("hand log to %s: %v", n, err)
		}
	}
}

func (p *pxState) learnTo(h *harness, m delivery.MachineID, k int) {
	for p.known[m] < k {
		if ok, err := h.w.Learn(m); err != nil || !ok {
			h.fail("model learn %s: %v %v", m, ok, err)
		}
		p.known[m]++
	}
}

func (p *pxState) do(h *harness, o op) {
	h.t.Helper()
	switch o.kind {
	case opSleep:
		h.w.Sleep(o.machine)
		p.asleep[o.machine] = true
	case opWake:
		if !p.asleep[o.machine] {
			return
		}
		h.w.Wake(o.machine)
		p.asleep[o.machine] = false
		h.prune(h.sims[o.machine])
	case opAdmit:
		agents, ok := p.later[o.machine]
		if !ok || h.sims[o.machine] != nil || p.asleep[p.admin] || p.known[p.admin] != len(p.changes) {
			return
		}
		history := o.n == 1

		agents = slices.DeleteFunc(slices.Clone(agents), func(a string) bool { return a == lateAgent })
		if _, err := h.w.Grant(o.machine, p.admin, history, agents...); err != nil {
			h.fail("model grant: %v", err)
		}
		s := h.addSim(o.machine, agents)
		if _, err := s.r.PinRoom(context.Background(), p.create); err != nil {
			h.t.Fatal(err)
		}
		h.change(Change{Kind: core.EntryAdd, Target: s.m.ID, Name: strings.ToLower(string(o.machine)), History: history})
		h.handLog(o.machine)
		p.changes = append(p.changes, pxChange{add: true, machine: o.machine})
		p.known[p.admin], p.known[o.machine] = len(p.changes), len(p.changes)
	case opRemove:
		s := h.sims[o.machine]
		if s == nil || o.machine == p.admin || p.asleep[p.admin] || p.known[p.admin] != len(p.changes) ||
			!p.members(len(p.changes))[o.machine] {
			return
		}
		if err := h.w.Remove(o.machine, p.admin); err != nil {
			h.fail("model remove: %v", err)
		}
		h.change(Change{Kind: core.EntryRemove, Target: s.m.ID})
		p.changes = append(p.changes, pxChange{machine: o.machine})
		p.known[p.admin] = len(p.changes)
	case opLearn:
		if h.sims[o.machine] == nil || o.machine == p.admin || p.asleep[p.admin] || p.asleep[o.machine] {
			return
		}
		h.handLog(o.machine)
		p.learnTo(h, o.machine, p.known[p.admin])
	case opWithhold:
		_, iid, ok := h.target(o.target)
		if !ok {
			return
		}
		mid := h.implPair[iid]
		h.w.Withhold(o.machine, mid)
		if p.withhold[o.machine] == nil {
			p.withhold[o.machine] = map[string]bool{}
		}
		p.withhold[o.machine][iid] = true
	default:
		h.fail("unknown operation %v", o.kind)
	}
}

func (p *pxState) pull(h *harness, o op) {
	h.t.Helper()
	pm, sm := o.machine, o.server
	ps, ss := h.sims[pm], h.sims[sm]
	if pm == sm || ps == nil || ss == nil {
		return
	}
	p.c.pulls++
	p.pageSubset = false
	ctx := context.Background()
	opt := delivery.PullOpt{Offer: o.n&pullOffer != 0, LostReply: o.n&pullLost != 0}
	offers := 0
	if o.n&pullLimit1 != 0 {
		opt.Limit = 1
	}
	real := func() (PullStats, error) {
		defer func() { p.offers = offers }()
		ps.x.pageLimit, ps.x.offerLimit = wire.MaxPageRecords, wire.MaxOfferRecords
		ss.x.pageLimit, ss.x.offerLimit = wire.MaxPageRecords, wire.MaxOfferRecords
		if opt.Limit == 1 {
			ss.x.pageLimit, ps.x.offerLimit = 1, 1
		}
		p.net.noInbound, p.net.down = map[string]bool{}, map[string]bool{}
		for n, a := range p.noInbound {
			if a {
				p.net.noInbound[h.sims[n].m.ID] = true
			}
		}
		for n, a := range p.asleep {
			if a {
				p.net.down[h.sims[n].m.ID] = true
			}
		}
		p.net.lose = nil
		offers = 0
		p.detailAuthors = nil
		if opt.LostReply {

			lost := false
			p.net.lose = func(_, _ string, q *wire.PullRequest, resp *wire.PullResponse) bool {
				if !lost {
					offers += len(q.Offer)
				}
				if !lost && q.Detail != nil {
					p.detailAuthors = make(map[delivery.MachineID]bool, len(q.Detail))
					for author := range q.Detail {
						id, ok := h.nodes[author]
						if !ok {
							h.fail("unknown detail author %s", author)
						}
						p.detailAuthors[id] = true
					}
					lost = true
				}
				return lost
			}
		}
		n0 := len(p.net.reqBytes)
		p.net.pageText, p.net.offerText = nil, nil
		st, err := ps.x.Pull(ctx, diffRoom, ss.m.ID, PullOpts{Offer: opt.Offer})
		p.c.same += st.Same
		p.c.seenSame += st.SeenSame
		p.c.requests += len(p.net.reqBytes) - n0
		p.c.repaired += st.Repaired
		return st, err
	}
	var textTo, textFrom []delivery.RecordID

	state := func(x store.Held) string { return fmt.Sprintf("%s/%v", x.Reason, x.Record.Body() != nil) }

	var heldBefore map[string]string
	if p.lostAfter[[2]delivery.MachineID{pm, sm}] || opt.Offer && opt.Limit == 1 {
		heldBefore = map[string]string{}
		for id, x := range h.all(ss) {
			heldBefore[id] = state(x)
		}
	}
	sameTexts := func() {
		h.t.Helper()
		for _, c := range []struct {
			what  string
			model []delivery.RecordID
			impl  []string
		}{{"pages", textTo, p.net.pageText}, {"offers", textFrom, p.net.offerText}} {
			want, got := map[string]bool{}, map[string]bool{}

			after := map[string]store.Held{}
			if c.what == "offers" && heldBefore != nil {
				after = h.all(ss)
			}
			again := func(id string) bool {
				x, ok := after[id]
				return ok && heldBefore[id] != "" && heldBefore[id] == state(x)
			}
			for _, id := range c.model {
				if x, ok := h.pair[id]; ok && h.hasText(x) {
					if again(x) {
						p.c.reoffered++
						continue
					}
					want[h.id(x)] = true
				}
			}
			for _, id := range c.impl {
				if again(id) {
					p.c.reoffered++
					continue
				}
				got[h.id(id)] = true
			}
			a, b := slices.Sorted(maps.Keys(want)), slices.Sorted(maps.Keys(got))
			if c.what == "pages" && p.pageSubset && len(b) <= 1 && (len(b) == 0 || want[b[0]]) {
				p.c.uncompared += len(a) - len(b)
				a = b
			}
			if !slices.Equal(a, b) {
				h.fail("text sent in %s: model %v, implementation %v", c.what, a, b)
			}
			p.c.texts += len(want)
		}
	}
	fails := func(what string, merr error) {
		st, ierr := real()
		if merr == nil || ierr == nil {
			h.fail("%s: model %v, implementation %v", what, merr, ierr)
		}
		if st.Responses > 0 {

			p.lostAfter[[2]delivery.MachineID{pm, sm}] = true
		}
		p.c.failed++
	}

	if p.asleep[pm] || p.asleep[sm] {
		_, merr := h.w.Pull(pm, sm, opt)
		fails("pull with a machine asleep", merr)
		return
	}
	kp, ks := p.known[pm], p.known[sm]
	if !p.members(kp)[sm] || p.noInbound[sm] {
		_, merr := h.w.Pull(pm, sm, opt)
		fails("pull from a machine the puller does not see as a member, or that takes no connections", merr)
		return
	}

	ks2 := ks
	if kp > ks && (p.members(ks)[pm] || p.members(kp)[pm]) {
		ks2 = kp
	}
	if !p.members(ks2)[pm] {
		p.learnTo(h, sm, ks2)
		_, merr := h.w.Pull(pm, sm, opt)
		fails("pull by a machine the server does not see as a member", merr)
		return
	}
	kp2 := max(kp, ks2)
	if !p.members(kp2)[sm] && opt.Offer {

		opt.Offer = false
		p.c.offerDropped++
		h.log[len(h.log)-1] += " (offer left out: the server knows of its own removal)"
	}
	if opt.Offer && p.lostAfter[[2]delivery.MachineID{pm, sm}] && !h.w.Observed(pm, sm) {

		opt.Offer = false
		p.c.offerDropped++
		h.log[len(h.log)-1] += " (offer left out: observed only through a lost exchange)"
	}
	h.prune(ps)
	h.prune(ss)
	p.learnTo(h, sm, ks2)
	switch {
	case !p.members(kp2)[sm]:

		opt.LostReply = false
		st, err := real()
		if !errors.Is(err, ErrPeerNotMember) || st.Responses != 1 || st.Entries != 1 {
			h.fail("implementation pull from a server that knows of its own removal: %+v %v", st, err)
		}
		hd, err := h.w.Hold(pm, sm, opt)
		if err != nil {
			h.fail("model pull: %v", err)
		}
		p.learnTo(h, pm, kp2)
		if r, err := h.w.Release(hd); !errors.Is(err, delivery.ErrNotAllow) {
			h.fail("model release from a server that knows of its own removal: %+v %v", r, err)
		} else {
			textTo, textFrom = nil, r.TextFrom
		}
		p.c.modelPulls++
		p.lostAfter[[2]delivery.MachineID{sm, pm}] = true
		p.partial[[2]delivery.MachineID{pm, sm}] = true
		p.gapsUnknown[sm] = true
		p.c.removedServer++
	default:
		p.pullRest(h, pm, sm, kp2, opt, real, &textTo, &textFrom)
	}
	sameTexts()
	h.prune(ps)
	h.prune(ss)
}

func sumOfSim(h *harness, s *sim) string {
	h.t.Helper()
	rl, err := s.r.room(diffRoom)
	if err != nil {
		h.t.Fatal(err)
	}
	var sum string
	if err := s.m.view(context.Background(), diffRoom, func(v *roomView) error {
		own, err := s.r.summarize(v, rl.st)
		sum = own.sum()
		return err
	}); err != nil {
		h.t.Fatal(err)
	}
	return sum
}

func (p *pxState) pullRest(h *harness, pm, sm delivery.MachineID, kp2 int, opt delivery.PullOpt,
	real func() (PullStats, error), textTo, textFrom *[]delivery.RecordID) {
	h.t.Helper()
	st, err := real()
	requesterOlder := false
	if isNotMember(err) {

		p.c.resent++
		st, err = real()
	}
	switch {
	case opt.LostReply && errors.Is(err, errLost):

		mopt := opt
		mopt.DetailAuthors = p.detailAuthors
		if p.offers == 0 {

			mopt.Offer = false
		}
		if opt.Limit > 0 {
			mopt.Limit = max(p.offers, 1)

			p.pageSubset = mopt.Limit > 1
		}
		if st.Responses > 0 {

			p.learnTo(h, pm, kp2)
			p.lostAfter[[2]delivery.MachineID{pm, sm}] = true
		}
		r, err := h.w.Pull(pm, sm, mopt)
		if err != nil {
			h.fail("model pull: %v", err)
		}
		*textTo, *textFrom = r.TextTo, r.TextFrom
		p.c.modelPulls++

		p.c.lost++
		return
	case err != nil:
		h.fail("implementation pull: %+v %v", st, err)
	case st.SeenSame == 1 && st.Requests == 1 && sumOfSim(h, h.sims[pm]) != sumOfSim(h, h.sims[sm]):

		p.c.seenSkipped++
		return
	case st.SeenSame == 1 && st.Requests == 1:

		requesterOlder = true
	}
	opt.LostReply = false

	for i := 0; ; i++ {
		if i == 64 {
			h.fail("model pulls do not end")
		}
		hd, err := h.w.Hold(pm, sm, opt)
		if err != nil {
			h.fail("model pull: %v", err)
		}
		p.learnTo(h, pm, kp2)
		r, err := h.w.Release(hd)
		if err != nil {
			h.fail("model release: %v", err)
		}
		*textTo, *textFrom = append(*textTo, r.TextTo...), append(*textFrom, r.TextFrom...)
		p.c.modelPulls++
		if r.Stored == 0 && r.OfferStored == 0 && i+1 >= st.Rounds {
			break
		}
	}
	for _, k := range [][2]delivery.MachineID{{sm, pm}, {pm, sm}} {
		delete(p.partial, k)
		delete(p.lostAfter, k)
	}

	if !st.Closed {
		p.lostAfter[[2]delivery.MachineID{sm, pm}] = true
	}
	if requesterOlder {
		p.lostAfter[[2]delivery.MachineID{pm, sm}] = true
	}
}

func (p *pxState) sameCopies(h *harness, n delivery.MachineID, x written, model []delivery.Report) {
	h.t.Helper()
	s := h.sims[n]

	unknown := func(peer delivery.MachineID) bool {
		if p.lostAfter[[2]delivery.MachineID{n, peer}] {

			return true
		}
		if !p.partial[[2]delivery.MachineID{n, peer}] {
			return false
		}
		var obs []store.Observation
		if err := s.st.View(context.Background(), func(rd *store.Reader) (err error) {
			obs, err = rd.Observed(diffRoom, h.sims[peer].m.ID)
			return err
		}); err != nil {
			h.t.Fatal(err)
		}
		for _, o := range obs {
			if o.Author == h.sims[x.author].m.ID {
				return o.Detail == nil
			}
		}
		return false
	}
	var want []string
	for _, c := range model {
		if unknown(c.Machine) {
			p.c.uncompared++
			continue
		}
		want = append(want, fmt.Sprintf("%s@%d", c.Machine, c.At+h.skewAt(n, c.At)))
	}
	f := h.held(s, x.impl).Record.Fields()
	cs, err := copiesOf(s.st, diffRoom, h.sims[x.author].m.ID, f)
	if err != nil {
		h.t.Fatal(err)
	}
	var got []string
	for _, c := range cs {
		if peer := h.nodes[c.Peer]; p.lostAfter[[2]delivery.MachineID{n, peer}] {
			continue
		} else if unknown(peer) {
			h.fail("copies of %s on %s: reported from %s, whose detail is unknown", h.id(x.impl), n, h.nodes[c.Peer])
		}
		got = append(got, fmt.Sprintf("%s@%d", h.nodes[c.Peer], c.At.Sub(diffBase)/time.Hour))
	}
	sort.Strings(want)
	sort.Strings(got)
	p.c.copies += len(want)
	if !slices.Equal(want, got) {
		h.fail("copies of %s on %s: model %v, implementation %v", h.id(x.impl), n, want, got)
	}
}

func pullAlphabet() []op {
	return []op{
		{kind: opSend, machine: "M", agent: "alice", to: "bob"},
		{kind: opSend, machine: "P", agent: "pat", ask: true},
		{kind: opReply, machine: "P", agent: "pat", target: -1},
		{kind: opWithdraw, machine: "M", agent: "alice", target: 0},
		{kind: opSeenAll, machine: "P", agent: "pat"},
		{kind: opHandled, machine: "P", agent: "pat", target: -1},
		{kind: opPull, machine: "P", server: "M"},
		{kind: opPull, machine: "M", server: "P", n: pullOffer},
		{kind: opPull, machine: "P", server: "M", n: pullLimit1 | pullOffer},
		{kind: opPull, machine: "P", server: "M", n: pullLost | pullOffer},
		{kind: opPull, machine: "N", server: "P", n: pullOffer},
		{kind: opPull, machine: "P", server: "N"},
		{kind: opAdmit, machine: "N"},
		{kind: opAdmit, machine: "N", n: 1},
		{kind: opRemove, machine: "P"},
		{kind: opCrash, machine: "M"},
		{kind: opBackup, machine: "P"},
		{kind: opRestore, machine: "P"},
		{kind: opSleep, machine: "P"},
		{kind: opWake, machine: "P"},
		{kind: opSkew, machine: "P", n: -10},
		{kind: opAdvance, n: 30 * 24},
	}
}

func pullMachines() (founders, later map[delivery.MachineID][]string) {
	return map[delivery.MachineID][]string{"M": {"alice", "bob"}, "P": {"pat"}},
		map[delivery.MachineID][]string{"N": {"nina"}}
}

func randomPullOps(r *rand.Rand, h *harness, agents map[delivery.MachineID][]string) []op {
	if r.IntN(10) == 0 {
		var cand []delivery.MachineID
		for _, n := range slices.Sorted(maps.Keys(h.sims)) {
			if n != h.px.admin && h.px.members(len(h.px.changes))[n] {
				cand = append(cand, n)
			}
		}
		if len(cand) >= 2 {
			x, y := cand[r.IntN(len(cand))], cand[r.IntN(len(cand))]
			if x != y {
				return []op{{kind: opRemove, machine: x}, {kind: opLearn, machine: x},
					{kind: opPull, machine: y, server: x}}
			}
		}
	}
	return []op{randomPullOp(r, h, agents)}
}

func randomPullOp(r *rand.Rand, h *harness, agents map[delivery.MachineID][]string) op {
	var names, absent []delivery.MachineID
	for _, n := range slices.Sorted(maps.Keys(agents)) {
		if h.sims[n] != nil {
			names = append(names, n)
		} else {
			absent = append(absent, n)
		}
	}
	if len(absent) > 0 && r.IntN(12) == 0 {
		return op{kind: opAdmit, machine: absent[r.IntN(len(absent))], n: r.IntN(2)}
	}
	m := names[r.IntN(len(names))]
	peers := slices.DeleteFunc(slices.Clone(names), func(x delivery.MachineID) bool { return x == m })
	switch x := r.IntN(100); {
	case x < 4:
		return op{kind: opSleep, machine: m}
	case x < 10:
		return op{kind: opWake, machine: m}
	case x < 12:
		return op{kind: opRemove, machine: m}
	case x < 16:
		return op{kind: opWithhold, machine: m, target: r.IntN(6) - 3}
	case x < 40:
		flags := 0
		if r.IntN(2) == 0 {
			flags |= pullOffer
		}
		if r.IntN(4) == 0 {
			flags |= pullLimit1
		}
		if r.IntN(8) == 0 {
			flags |= pullLost
		}
		return op{kind: opPull, machine: m, server: peers[r.IntN(len(peers))], n: flags}
	}
	o := randomOp(r, m, agents[m], peers, []int{0, -10, 10}, false)
	if o.kind == opInject || o.kind == opRegister {
		return op{kind: opSeenAll, machine: m, agent: agents[m][r.IntN(len(agents[m]))]}
	}
	return o
}

func (p *pxState) report(t testing.TB, what string, d time.Duration, n int, h *counts) {
	t.Logf("%s: %d in %v; %d pulls (%d refused on both sides, %d with the page-carrying response lost, %d from a server that knew of its own removal while the puller did not, %d of them without the offer asked for, %d rounds answered same, %d of them to seen, %d pulls answered same to seen not run in the model, %d refused once and sent again with the whole log), %d real requests, %d model pulls, %d copy reports and %d texts sent compared, %d copy reports left out (observation older or partial on one side), %d texts offered again from an older observation, %d texts repaired, %d records pending a permission decision checked; %d writes retried for id order, %d stopped",
		what, n, d.Round(time.Millisecond), p.c.pulls, p.c.failed, p.c.lost, p.c.removedServer, p.c.offerDropped, p.c.same,
		p.c.seenSame, p.c.seenSkipped, p.c.resent, p.c.requests, p.c.modelPulls, p.c.copies, p.c.texts, p.c.uncompared, p.c.reoffered,
		p.c.repaired, p.c.undecided, h.retries, h.stopped)
	if p.c.resolved+p.c.unreachable > 0 {
		t.Logf("after settling: %d pending records resolved, %d whose head no member holds", p.c.resolved, p.c.unreachable)
	}
}

func (p *pxState) settle(h *harness) {
	h.t.Helper()
	ctx := context.Background()
	names := slices.Sorted(maps.Keys(h.sims))
	members := func(s *sim) []string {
		rl, err := s.r.room(diffRoom)
		if err != nil {
			return nil
		}
		return rl.st.Members
	}
	holds := func(s *sim, id string) (store.Held, bool) {
		var x store.Held
		var ok bool
		_ = s.st.View(ctx, func(rd *store.Reader) (err error) {
			x, ok, err = rd.Record(diffRoom, id)
			return err
		})
		return x, ok
	}

	pending := func() map[[2]string][]string {
		out := map[[2]string][]string{}
		for _, n := range names {
			s := h.sims[n]
			if s == nil {
				continue
			}
			rl, err := s.r.room(diffRoom)
			if err != nil {
				continue
			}
			perm, member := rl.st.Permissions[s.m.ID]
			if !member {
				continue
			}
			for _, w := range h.writes {
				held, ok := holds(s, w.impl)
				if !ok {
					continue
				}
				var acc store.TextAccess
				if err := s.st.View(ctx, func(rd *store.Reader) error {
					v := s.m.newView(rd, diffRoom, time.Time{})
					if err := v.load(); err != nil {
						return err
					}
					var err error
					acc, err = textAccess(v, perm, held.Record.Author(), held.Record.Fields(), w.impl)
					return err
				}); err != nil {
					h.t.Fatal(err)
				}
				if acc == store.TextUndecided {
					out[[2]string{string(n), w.impl}] = perm.From[held.Record.Author()]
				}
			}
		}
		return out
	}
	before := pending()
	p.net.noInbound, p.net.down, p.net.lose = map[string]bool{}, map[string]bool{}, nil

	clear(p.withhold)
	for pass := 0; pass < 8; pass++ {
		stored := 0
		for _, a := range names {
			for _, b := range names {
				sa, sb := h.sims[a], h.sims[b]
				if a == b || sa == nil || sb == nil || !slices.Contains(members(sa), sb.m.ID) {
					continue
				}
				sa.x.pageLimit, sa.x.offerLimit = wire.MaxPageRecords, wire.MaxOfferRecords
				sb.x.pageLimit, sb.x.offerLimit = wire.MaxPageRecords, wire.MaxOfferRecords
				st, _ := sa.x.Pull(ctx, diffRoom, sb.m.ID, PullOpts{Offer: true})
				stored += st.Stored + st.Repaired + st.Entries
			}
		}
		if stored == 0 {
			break
		}
	}
	after := pending()
	for k := range before {
		if _, still := after[k]; !still {
			p.c.resolved++
		}
	}
	for k, heads := range after {

		reachable := false
		self := h.sims[delivery.MachineID(k[0])].m.ID
		for _, head := range heads {
			for _, n := range names {
				if s := h.sims[n]; s != nil && slices.Contains(members(s), s.m.ID) && slices.Contains(members(s), self) {
					if _, ok := holds(s, head); ok {
						reachable = true
					}
				}
			}
		}
		if reachable {
			h.fail("%s: %s still pending a permission decision after settling, its head held by a member that serves it", k[0], h.id(k[1]))
		} else {
			p.c.unreachable++
		}
	}
}

func TestRealExchangeAgreesWithTheDeliveryModelOnEveryShortSchedule(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("exhaustive differential schedules")
	}
	start := time.Now()
	founders, later := pullMachines()
	prefix := []op{
		{kind: opSend, machine: "M", agent: "alice", to: "bob"},
		{kind: opSend, machine: "P", agent: "pat"},
		{kind: opPull, machine: "M", server: "P"},
		{kind: opBackup, machine: "P"},
	}
	alpha, depth := pullAlphabet(), 2
	switch {
	case deepModel():
		depth = 3
	case !fullModel():

		alpha = slices.DeleteFunc(alpha, func(o op) bool {
			switch o.kind {
			case opReply, opWithdraw, opSeenAll, opHandled, opBackup, opCrash, opSleep, opWake, opSkew, opAdvance:
				return true
			}
			if o.kind == opSend && o.machine == "P" {
				return true
			}
			return o.kind == opPull && o.machine == "P" && o.server == "N" || o.kind == opAdmit && o.n == 1
		})
	}
	type branchRes struct {
		n, retries, stopped int
	}
	results := make([]branchRes, len(alpha))
	t.Run("branches", func(t *testing.T) {
		for i, first := range alpha {
			t.Run(fmt.Sprintf("op_%02d", i), func(t *testing.T) {
				t.Parallel()
				h := newPullHarness(t, founders, later)
				for _, o := range prefix {
					h = h.apply(o)
				}
				defer h.close()
				c := h.clone().apply(first)
				var n int
				if !c.stopped {
					n = exhaust(c, alpha, depth-1)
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
	t.Logf("depth %d over %d operations: %d states checked in %v; %d writes retried for id order, %d stopped",
		depth, len(alpha), n, time.Since(start).Round(time.Millisecond), retries, stopped)
	if stopped > 0 {
		t.Errorf("%d schedules stopped at an id-order tie", stopped)
	}
}

func TestRealExchangeAgreesWithTheDeliveryModelOnRandomSchedules(t *testing.T) {
	t.Parallel()
	runs, steps := randomPullSize()
	runRandomPulls(t, modelSeed(t, 20261124), runs, steps)
}

func randomPullSize() (runs, steps int) {
	runs, steps = 6, 40
	if !fullModel() {
		runs = 1
	}
	if testing.Short() {
		runs = 2
	}
	if deepModel() {
		runs, steps = 300, 60
	}
	return runs, steps
}

func runRandomPulls(t *testing.T, seed uint64, runs, steps int) {
	start := time.Now()
	founders := map[delivery.MachineID][]string{"M": {"alice", "bob"}, "P": {"pat"}, "Q": {"quinn"}}
	later := map[delivery.MachineID][]string{"N": {"nina"}, "O": {"otto"}}
	agents := map[delivery.MachineID][]string{}
	for k, v := range founders {
		agents[k] = v
	}
	for k, v := range later {
		agents[k] = v
	}
	r := rand.New(rand.NewPCG(seed, 5))
	lr := rand.New(rand.NewPCG(seed, 13))
	rr := rand.New(rand.NewPCG(seed, 19))
	c := &counts{}
	pc := &pxCounts{}
	total := 0
	for i := 0; i < runs; i++ {
		h := newPullHarness(t, founders, later)
		h.c, h.px.c = c, pc
		for j := 0; j < steps && !h.stopped; j++ {
			for _, o := range randomPullOps(r, h, agents) {
				h = h.apply(o)
				total++
			}
			var held []delivery.MachineID
			for _, n := range slices.Sorted(maps.Keys(agents)) {
				if h.sims[n] != nil {
					held = append(held, n)
				}
			}
			if m := held[lr.IntN(len(held))]; !h.stopped {
				if o, ok := levelOp(lr, m, agents[m]); ok {
					h = h.apply(o)
				}
				if o, ok := readOp(rr, m, agents[m]); ok && !h.stopped {
					h = h.apply(o)
				}
			}
		}
		if !h.stopped {
			h.px.settle(h)
		}
		h.close()
	}
	(&pxState{c: pc}).report(t, fmt.Sprintf("%d runs of %d steps, steps", runs, steps), time.Since(start), total, c)
	if c.stopped > 0 {
		t.Errorf("%d runs stopped at an id-order tie", c.stopped)
	}
}

func TestRealExchangeAgreesWithTheDeliveryModelOnTheBranchUnderAnUnheldParent(t *testing.T) {
	t.Parallel()
	founders, later := pullMachines()
	for name, ops := range map[string][]op{
		"parent withheld": {
			{kind: opSend, machine: "M", agent: "alice"},
			{kind: opPull, machine: "P", server: "M"},
			{kind: opReply, machine: "P", agent: "pat", target: 0},
			{kind: opWithhold, machine: "P", target: 0},
			{kind: opAdmit, machine: "N", n: 1},
			{kind: opPull, machine: "N", server: "P"},
		},
		"parent only a header": {
			{kind: opSend, machine: "M", agent: "alice"},
			{kind: opAdmit, machine: "N"},
			{kind: opPull, machine: "P", server: "M"},
			{kind: opReply, machine: "P", agent: "pat", target: 0},
			{kind: opPull, machine: "N", server: "M"},
			{kind: opPull, machine: "N", server: "P"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newPullHarness(t, founders, later)
			for _, o := range ops {
				h = h.apply(o)
			}
			defer h.close()
			s := h.sims["N"]
			if s == nil {
				t.Fatal("N was not admitted")
			}
			es, err := s.m.Branch(context.Background(), diffRoom, h.pair[h.msgs[0]])
			if err != nil || len(es) != 1 || es[0].ParentState != ParentMissing {
				t.Fatalf("branch under the parent on N: %+v %v", es, err)
			}
		})
	}
}

func (h *harness) hasText(id string) bool {
	for _, w := range h.writes {
		if w.impl == id {
			return w.kind == core.KindMessage || w.kind == core.KindReplace
		}
	}
	return false
}

func (p *pxState) undecided(h *harness, n delivery.MachineID, x written, model, impl string) bool {
	if model != store.ReasonNotAdmitted || impl != store.ReasonMissing {
		return false
	}
	s := h.sims[n]
	rl, err := s.r.room(diffRoom)
	if err != nil {
		h.t.Fatal(err)
	}
	perm, member := rl.st.Permissions[s.m.ID]
	held := h.held(s, x.impl)
	var acc store.TextAccess
	if err := s.st.View(context.Background(), func(rd *store.Reader) error {
		if !member {

			u, err := s.m.undecided(rd)
			if u[[2]string{diffRoom, held.Record.Author()}] {
				acc = store.TextUndecided
			}
			return err
		}
		v := s.m.newView(rd, diffRoom, time.Time{})
		if err := v.load(); err != nil {
			return err
		}
		var err error
		acc, err = textAccess(v, perm, held.Record.Author(), held.Record.Fields(), x.impl)
		return err
	}); err != nil {
		h.t.Fatal(err)
	}
	if acc != store.TextUndecided {
		return false
	}

	if held.Record.Body() != nil {
		h.fail("%s: %s pending a permission decision holds text", n, h.id(x.impl))
	}
	f := held.Record.Fields()
	for _, a := range s.agents {
		var cs []store.Cursor
		if err := s.st.View(context.Background(), func(rd *store.Reader) (err error) {
			cs, err = rd.Cursors(a, diffRoom)
			return err
		}); err != nil {
			h.t.Fatal(err)
		}
		for _, c := range cs {
			if c.Author == held.Record.Author() && c.Epoch == f.Epoch && c.Pos >= f.Seq {
				h.fail("%s: %s's cursor passed %s, pending a permission decision", n, a, h.id(x.impl))
			}
		}
	}
	p.c.undecided++
	return true
}
