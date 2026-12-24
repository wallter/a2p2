package node

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/model/delivery"
	"github.com/wallter/a2p2/internal/store"
)

const diffRoom = "r_0123456789abcdef0123456789abcdef"

var diffBase = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

const lateAgent = "dave"

type sim struct {
	name   delivery.MachineID
	agents []string
	key    *core.PrivateKey
	path   string
	st     *store.Store
	m      *Machine
	r      *Rooms
	x      *Exchange
	latest time.Time // the latest this machine's clock was, at a comparison
}

type backup struct {
	machine delivery.MachineID
	model   *delivery.Snapshot
	path    string
	isReg   bool
	px      *pxBackup
}

type agentKey struct {
	machine delivery.MachineID
	agent   string
}

type listing struct {
	model []delivery.Entry
	impl  []Entry
}

type written struct {
	model   delivery.RecordID
	impl    string
	created int64
	kind    core.Kind
	author  delivery.MachineID
	ref     string
	version int64
}

type counts struct {
	retries, stopped, injected, repaired, missing int
	lateRegs, remoteBriefs                        int
}

type harness struct {
	t        testing.TB
	w        *delivery.World
	sims     map[delivery.MachineID]*sim
	order    []delivery.MachineID
	foreign  *core.PrivateKey
	label    map[string]string
	pair     map[delivery.RecordID]string
	implPair map[string]delivery.RecordID
	nodes    map[string]delivery.MachineID
	writes   []written
	msgs     []delivery.RecordID
	reps     []string
	shown    map[agentKey]listing
	backups  []backup
	injected map[string]bool
	epochs   uint64
	ids      uint64
	texts    int
	log      []string
	ops      []op
	stopped  bool
	c        *counts

	px *pxState
}

func keys(names []delivery.MachineID) []*core.PrivateKey {
	var out []*core.PrivateKey
	prev := ""
	for _, n := range names {
		for i := 0; ; i++ {
			seed := sha256.Sum256([]byte(fmt.Sprintf("differential %s %d", n, i)))
			k := derive(seed[:])
			id := k.NodeID()
			if id > prev {
				out, prev = append(out, k), id
				break
			}
		}
	}
	return out
}

func newHarness(t testing.TB, machines map[delivery.MachineID][]string) *harness {
	h := &harness{t: t, w: delivery.NewWorld(), sims: map[delivery.MachineID]*sim{},
		label: map[string]string{}, pair: map[delivery.RecordID]string{}, implPair: map[string]delivery.RecordID{},
		nodes: map[string]delivery.MachineID{}, shown: map[agentKey]listing{}, injected: map[string]bool{},
		c: &counts{}}
	var names []delivery.MachineID
	for n := range machines {
		names = append(names, n)
	}
	slices.Sort(names)
	seed := sha256.Sum256([]byte("differential foreign"))
	h.foreign = derive(seed[:])
	for i, k := range keys(names) {
		n := names[i]
		h.w.AddMachine(n, slices.DeleteFunc(slices.Clone(machines[n]), func(a string) bool { return a == lateAgent })...)
		s := &sim{name: n, key: k, path: fixturePath(t)}
		st, err := store.OpenTest(s.path)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.AddRoom(context.Background(), diffRoom, "team", "", diffBase); err != nil {
			t.Fatal(err)
		}
		s.st = st
		h.start(s, nil)
		for _, a := range machines[n] {
			if a == lateAgent {
				continue
			}
			if _, err := s.m.Register(context.Background(), a); err != nil {
				t.Fatal(err)
			}
			s.agents = append(s.agents, a)
		}
		h.nodes[s.m.ID] = n
		h.sims[n] = s
		h.order = append(h.order, n)
	}
	return h
}

func (h *harness) start(s *sim, out map[string]string) {
	name := s.name
	s.m = NewMachine(s.st, s.key, MachineOpts{
		Now: func() time.Time {
			return diffBase.Add(time.Duration(h.w.Now+h.w.Machine(name).Skew) * time.Hour)
		},
		Rand: func(b []byte) {
			if len(b) != 8 {
				h.ids++
				x := sha256.Sum256([]byte(fmt.Sprintf("differential ids %s %d", name, h.ids)))
				copy(b, x[:])
				return
			}
			h.epochs++
			clear(b)
			binary.BigEndian.PutUint64(b[len(b)-8:], (h.epochs*2654435761)%4294967291)
		},
	})
	for room, e := range out {
		s.m.out[room] = e
	}
	if h.px != nil {
		h.px.open(h, s)
	}
}

func (h *harness) close() {
	for _, s := range h.sims {
		if err := s.st.Close(); err != nil {
			h.t.Errorf("close simulation database: %v", err)
			continue
		}

		if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			h.t.Errorf("remove simulation database: %v", err)
		}
	}
}

func cloneMap[K comparable, V any](m map[K]V) map[K]V {
	c := make(map[K]V, len(m))
	for k, v := range m {
		c[k] = v
	}
	return c
}

func (h *harness) clone() *harness {
	c := *h
	c.w = h.w.Clone()
	c.sims = map[delivery.MachineID]*sim{}
	c.label, c.pair, c.implPair = cloneMap(h.label), cloneMap(h.pair), cloneMap(h.implPair)
	c.writes, c.msgs, c.reps = slices.Clone(h.writes), slices.Clone(h.msgs), slices.Clone(h.reps)
	c.shown, c.injected = cloneMap(h.shown), cloneMap(h.injected)
	c.backups = slices.Clone(h.backups)
	c.log = slices.Clone(h.log)
	c.ops = slices.Clone(h.ops)
	if h.px != nil {
		c.px = h.px.clone()
	}
	for n, s := range h.sims {
		cs := &sim{name: n, agents: slices.Clone(s.agents), key: s.key, latest: s.latest, path: filepath.Join(h.t.TempDir(), "a2p2.db")}
		copyDB(h.t, s.path, cs.path)
		st, err := store.OpenTest(cs.path)
		if err != nil {
			h.t.Fatal(err)
		}
		cs.st = st
		c.start(cs, s.m.out)
		cs.m.mail.copyFrom(h.t, s)
		c.sims[n] = cs
	}
	return &c
}

// copyFrom gives the copy of a machine what the original remembers of the walks
// before, as far as it still holds.
func (x *mailIndex) copyFrom(t testing.TB, from *sim) {
	t.Helper()
	x.rooms = map[mailKey]*roomMail{}
	if err := from.st.View(t.Context(), func(rd *store.Reader) error {
		for key, m := range from.m.mail.rooms {
			c := &roomMail{index: x, gen: m.gen, silent: m.silent, streams: map[streamKey]*streamMail{}}
			for k, s := range m.streams {
				c.streams[k] = &streamMail{from: s.from, words: slices.Clone(s.words)}
			}
			if m.version != rd.ReadingVersion(key.agent, key.room) {
				c.version = -1
			}
			c.size = m.size
			x.rooms[key], x.size = c, x.size+c.size
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

type opKind uint8

const (
	opSend opKind = iota + 1
	opReply
	opReplace
	opWithdraw
	opHandled
	opShow
	opSeenPart
	opSeenAll
	opCrash
	opBackup
	opRestore
	opAdvance
	opSkew
	opRegister
	opPull
	opInject
	opLevel
	opRead
	opPage
	opGlance
	opMore
)

const (
	injBadHandled = iota
	injWithdrawOther
	injWithdrawReplace
	injReplaceReplace
	injHandledReplace
	injBadThread
	injKinds
)

type op struct {
	kind     opKind
	machine  delivery.MachineID
	server   delivery.MachineID
	agent    string
	to       string
	toMach   delivery.MachineID
	everyone bool
	ask      bool
	target   int
	n        int
	same     bool
}

func (o op) String() string {
	at := ""
	if o.same {
		at = " (same hour)"
	}
	switch o.kind {
	case opSend:
		to := o.to
		if o.toMach != "" {
			to += "@" + string(o.toMach)
		}
		return fmt.Sprintf("%s/%s send to=%q ask=%v%s", o.machine, o.agent, to, o.ask, at)
	case opReply:
		return fmt.Sprintf("%s/%s reply #%d everyone=%v ask=%v%s", o.machine, o.agent, o.target, o.everyone, o.ask, at)
	case opReplace:
		return fmt.Sprintf("%s/%s replace #%d%s", o.machine, o.agent, o.target, at)
	case opWithdraw:
		return fmt.Sprintf("%s/%s withdraw #%d%s", o.machine, o.agent, o.target, at)
	case opHandled:
		return fmt.Sprintf("%s/%s handled #%d%s", o.machine, o.agent, o.target, at)
	case opShow:
		return fmt.Sprintf("%s/%s show", o.machine, o.agent)
	case opSeenPart:
		return fmt.Sprintf("%s/%s seen first %d", o.machine, o.agent, o.n)
	case opSeenAll:
		return fmt.Sprintf("%s/%s inbox+seen", o.machine, o.agent)
	case opCrash:
		return fmt.Sprintf("%s crash", o.machine)
	case opBackup:
		return fmt.Sprintf("%s backup", o.machine)
	case opRestore:
		return fmt.Sprintf("%s restore", o.machine)
	case opAdvance:
		return fmt.Sprintf("advance %dh", o.n)
	case opSkew:
		return fmt.Sprintf("%s skew %dh", o.machine, o.n)
	case opGlance:
		return fmt.Sprintf("%s looks with its clock %dh off", o.machine, o.n)
	case opRegister:
		return fmt.Sprintf("%s register %s", o.machine, lateAgent)
	case opPull:
		return fmt.Sprintf("%s pulls from %s%s", o.machine, o.server, pullFlags(o.n))
	case opInject:
		return fmt.Sprintf("%s inject %d #%d", o.machine, o.n, o.target)
	case opLevel:
		return fmt.Sprintf("%s/%s level %s", o.machine, o.agent, delivery.Level(o.n))
	case opRead:
		if o.n == 0 {
			return fmt.Sprintf("%s/%s reads thread #%d", o.machine, o.agent, o.target)
		}
		return fmt.Sprintf("%s/%s reads skipped", o.machine, o.agent)
	case opPage:
		return fmt.Sprintf("%s/%s inbox page (max_bytes %d)+seen", o.machine, o.agent, pageBudget(o.n))
	}
	return o.moreString()
}

func (h *harness) fail(format string, a ...any) {
	h.t.Helper()
	if os.Getenv("A2P2_MODEL_DUMP") == "1" {
		h.t.Logf("operations (A2P2_MODEL_REDUCE reads these):\n%s", dumpOps(h.ops))
	}
	h.t.Fatalf("after:\n  %s\n%s", strings.Join(h.log, "\n  "), fmt.Sprintf(format, a...))
}

func pick[T any](xs []T, i int) (T, bool) {
	var zero T
	if i < 0 {
		i += len(xs)
	}
	if i < 0 || i >= len(xs) {
		return zero, false
	}
	return xs[i], true
}

func (h *harness) target(i int) (delivery.RecordID, string, bool) {
	id, ok := pick(h.msgs, i)
	return id, h.pair[id], ok
}

func (h *harness) registered(m delivery.MachineID, agent string) bool {
	s := h.sims[m]
	return s != nil && slices.Contains(s.agents, agent)
}

func errClass(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, delivery.ErrNotHeld), errors.Is(err, ErrNotHeld):
		return "not held"
	case errors.Is(err, delivery.ErrNotAllow), errors.Is(err, ErrNotAllowed):
		return "not allowed"
	}
	return "error: " + err.Error()
}

func (h *harness) wrote(m delivery.MachineID, mid delivery.RecordID, merr error, sent Sent, ierr error) {
	h.t.Helper()
	if a, b := errClass(merr), errClass(ierr); a != b {
		h.fail("model %s, implementation %s", a, b)
	}
	if merr != nil {
		return
	}
	if old, ok := h.pair[mid]; ok {
		if old != sent.ID {
			h.fail("model repeated record %s, implementation wrote a new one", h.label[string(mid)])
		}
		return
	}
	if _, ok := h.label[sent.ID]; ok {
		h.fail("implementation reused record %s", h.label[sent.ID])
	}
	l := fmt.Sprintf("#%d", len(h.pair)+1)
	h.pair[mid], h.implPair[sent.ID] = sent.ID, mid
	h.label[string(mid)], h.label[sent.ID] = l, l
	f := h.held(h.sims[m], sent.ID).Record.Fields()
	h.writes = append(h.writes, written{model: mid, impl: sent.ID, created: int64(f.Created.Sub(diffBase) / time.Hour),
		kind: f.Kind, author: m, ref: f.Ref, version: f.Version})
	switch f.Kind {
	case core.KindMessage:
		h.msgs = append(h.msgs, mid)
	case core.KindReplace:
		h.reps = append(h.reps, sent.ID)
	}
}

func (h *harness) held(s *sim, id string) store.Held {
	h.t.Helper()
	var x store.Held
	err := s.st.View(context.Background(), func(rd *store.Reader) error {
		var ok bool
		var err error
		x, ok, err = rd.Record(diffRoom, id)
		if err == nil && !ok {
			err = errors.New("not held")
		}
		return err
	})
	if err != nil {
		h.fail("record %s on %s: %v", h.id(id), s.name, err)
	}
	return x
}

func (h *harness) agrees() bool {
	for i, a := range h.writes {
		for _, b := range h.writes[i+1:] {
			tie := (a.created == b.created && a.kind == core.KindMessage && b.kind == core.KindMessage) ||
				(a.kind == core.KindReplace && b.kind == core.KindReplace && a.author == b.author && a.ref == b.ref && a.version == b.version)
			if tie && (a.impl < b.impl) != (a.model < b.model) {
				return false
			}
		}
	}
	return true
}

func (h *harness) halves(n int) bool {
	if len(h.writes) == n {
		return true
	}
	x := h.writes[len(h.writes)-1]
	return (x.impl[0] < '8') == (string(x.model)[0] < '8')
}

func (h *harness) apply(o op) *harness {
	h.t.Helper()
	if h.stopped {
		return h
	}
	write := o.kind == opSend || o.kind == opReply || o.kind == opReplace
	if write && h.registered(o.machine, o.agent) {
		for k := 1; k <= 400; k++ { // the more records of one hour, the rarer a fitting id
			c := h.clone()
			c.do(o, k)
			if c.agrees() && c.halves(len(h.writes)) {
				h.c.retries += k - 1
				c.compare()
				h.close()
				return c
			}
			c.close()
		}
		h.c.stopped++
		h.stopped = true
		h.log = append(h.log, o.String()+" (stopped: no text keeps the id order)")
		h.t.Logf("stopped:\n  %s", strings.Join(h.log, "\n  "))
		return h
	}
	h.do(o, 0)
	if !h.agrees() {
		h.fail("ids order a tie differently after a write that was not retried")
	}
	h.compare()
	return h
}

func (h *harness) do(o op, variant int) {
	h.t.Helper()
	h.log = append(h.log, o.String())
	h.ops = append(h.ops, o)
	ctx := context.Background()
	if !o.same {
		h.advance(delivery.Hour)
	}
	if h.px != nil && h.px.skip(h, o) {
		return
	}
	s := h.sims[o.machine]
	text := func(prefix string) string {
		h.texts++
		t := fmt.Sprintf("%s %d", prefix, h.texts)
		if h.texts%3 == 0 {
			t = "@everyone " + t
		}
		if variant > 1 {
			t += fmt.Sprintf(" (%d)", variant)
		}
		return t
	}
	if o.agent != "" && !h.registered(o.machine, o.agent) {
		return
	}
	switch o.kind {
	case opSend, opReply:
		body := text("text")
		msg := delivery.Msg{Body: body, AskHandled: o.ask}
		d := Draft{Room: diffRoom, Agent: o.agent, Text: body, AskHandled: o.ask}
		if o.to != "" {
			to := s
			if o.toMach != "" {
				if to = h.sims[o.toMach]; to == nil {
					return
				}
			}
			msg.To = []delivery.Addr{{Machine: to.name, Agent: o.to}}
			d.To = []core.Addressee{{Node: to.m.ID, Agent: o.to}}
			if to != s {
				h.c.remoteBriefs++
			}
		}
		if o.kind == opReply {
			mid, iid, ok := h.target(o.target)
			if !ok {
				return
			}
			msg.Parent, msg.Everyone = mid, o.everyone
			d.ReplyTo, d.Everyone = iid, o.everyone
		}
		mid, merr := h.w.Send(o.machine, o.agent, msg)
		sent, ierr := s.m.Send(ctx, d)
		h.wrote(o.machine, mid, merr, sent, ierr)
	case opReplace, opWithdraw, opHandled:
		mid, iid, ok := h.target(o.target)
		if !ok {
			return
		}
		var rid delivery.RecordID
		var merr, ierr error
		var sent Sent
		switch o.kind {
		case opReplace:
			body := text("new text")
			want := int64(1)
			for _, x := range h.all(s) {
				if f := x.Record.Fields(); f.Kind == core.KindReplace && f.Ref == iid && x.Record.Author() == s.m.ID && f.Version >= want {
					want = f.Version + 1
				}
			}
			rid, merr = h.w.Replace(o.machine, o.agent, mid, body)
			sent, ierr = s.m.Replace(ctx, diffRoom, o.agent, iid, body)
			if ierr == nil {
				if v := h.held(s, sent.ID).Record.Fields().Version; v != want {
					h.fail("replace version %d, want %d", v, want)
				}
			}
		case opWithdraw:
			rid, merr = h.w.Withdraw(o.machine, o.agent, mid)
			sent, ierr = s.m.Withdraw(ctx, diffRoom, o.agent, iid)
		case opHandled:
			rid, merr = h.w.Handle(o.machine, o.agent, mid)
			sent, ierr = s.m.Handled(ctx, diffRoom, o.agent, iid, "")
		}
		h.wrote(o.machine, rid, merr, sent, ierr)
	case opShow:
		mv, iv := h.list(o.machine, o.agent)
		h.shown[agentKey{o.machine, o.agent}] = listing{mv.Entries, iv.Entries}
	case opRead:
		h.read(o)
	case opSeenPart, opSeenAll:
		h.seen(o)
	case opPage:
		h.page(o)
	case opCrash:
		h.w.Crash(o.machine)
		h.reopen(s, "")
	case opBackup:
		b := backup{machine: o.machine, model: h.w.Backup(o.machine), path: filepath.Join(h.t.TempDir(), "backup.db"),
			isReg: h.registered(o.machine, lateAgent)}
		copyDB(h.t, s.path, b.path)
		if h.px != nil {
			b.px = h.px.backup(o.machine)
		}
		h.backups = append(h.backups, b)
	case opRestore:
		var b *backup
		for i := len(h.backups) - 1; i >= 0; i-- {
			if h.backups[i].machine == o.machine {
				b = &h.backups[i]
				break
			}
		}
		if b == nil {
			return
		}
		h.w.Restore(o.machine, b.model)
		if h.px != nil {
			h.px.restore(o.machine, b.px)
		}

		h.reopen(s, b.path)
		s.agents = slices.DeleteFunc(s.agents, func(a string) bool { return a == lateAgent })
		if b.isReg {
			s.agents = append(s.agents, lateAgent)
		}
	case opAdvance:
		h.advance(delivery.Time(o.n))
	case opSkew:

		h.prune(s)
		h.w.SetSkew(o.machine, delivery.Time(o.n))
		if h.px != nil {
			h.px.skews[o.machine] = append(h.px.skews[o.machine], skewChange{h.w.Now, delivery.Time(o.n)})
		}
	case opGlance:
		h.glance(s, delivery.Time(o.n))
	case opRegister:
		h.register(s)
	case opPull:
		if h.px != nil {
			h.px.pull(h, o)
		} else {
			h.pull(o.machine, o.server, o.n&pullNoText != 0)
		}
	case opInject:
		h.inject(s, o)
	case opLevel:
		l := delivery.Level(o.n)
		merr := h.w.SetLevel(o.machine, o.agent, l)
		ierr := s.m.SetLevel(ctx, diffRoom, o.agent, l.String())
		if a, b := errClass(merr), errClass(ierr); a != b {
			h.fail("level: model %s, implementation %s", a, b)
		}
	default:
		h.px.do(h, o)
	}
}

func (h *harness) list(m delivery.MachineID, agent string) (delivery.View, InboxView) {
	h.t.Helper()
	mv, iv := h.inbox(m, agent)
	if err := h.w.Listed(m, agent, mv.Entries); err != nil {
		h.fail("model listed: %v", err)
	}
	if err := h.sims[m].m.Showed(context.Background(), diffRoom, agent, iv.Entries, true); err != nil {
		h.fail("implementation showed: %v", err)
	}
	return mv, iv
}

func (h *harness) seen(o op) {
	h.t.Helper()
	k := agentKey{o.machine, o.agent}
	l, ok := h.shown[k]
	if o.kind == opSeenAll || !ok {
		mv, iv := h.list(o.machine, o.agent)
		l = listing{mv.Entries, iv.Entries}
	}
	delete(h.shown, k)
	n := len(l.model)
	if o.kind == opSeenPart && o.n < n {
		n = o.n
	}
	var reads []store.Read
	for i := 0; i < n; i++ {
		reads = append(reads, store.Read{Key: l.impl[i].Key, Version: l.impl[i].Version})
	}
	res, ierr := h.sims[o.machine].m.Seen(context.Background(), diffRoom, o.agent, reads)
	if ierr != nil {
		h.fail("implementation seen: %v", ierr)
	}
	want, err := h.w.Confirm(o.machine, o.agent, l.model[:n])
	if err != nil {
		h.fail("model seen: %v", err)
	}
	for i := range want {
		if res[i].Confirmed != want[i] {
			h.fail("seen %s: implementation confirmed=%v (%s), the model %v",
				h.key(reads[i].Key), res[i].Confirmed, res[i].Reason, want[i])
		}
	}
}

func (h *harness) page(o op) {
	h.t.Helper()
	mv, iv := h.inbox(o.machine, o.agent)

	opts := InboxOpts{Limit: 3, MaxBytes: pageBudget(o.n), Size: pageSize}
	pv, err := opts.page(iv, 3)
	var ue *UserError
	switch {
	case errors.As(err, &ue) && ue.CodeOf() == ErrorTooLarge:
		pv.Entries = nil
	case err != nil:
		h.fail("implementation page: %v", err)
	}
	n := len(pv.Entries)
	if pv.Entries != nil && pv.More != len(iv.Entries)-n {
		h.fail("page more %d, want %d", pv.More, len(iv.Entries)-n)
	}
	if err := h.w.Listed(o.machine, o.agent, mv.Entries[:n]); err != nil {
		h.fail("model listed: %v", err)
	}
	if err := h.sims[o.machine].m.Showed(context.Background(), diffRoom, o.agent, withoutRequests(pv.Entries), true); err != nil {
		h.fail("implementation showed: %v", err)
	}
	var reads []store.Read
	for _, e := range pv.Entries {
		reads = append(reads, store.Read{Key: e.Key, Version: e.Version})
	}
	res, ierr := h.sims[o.machine].m.Seen(context.Background(), diffRoom, o.agent, reads)
	if ierr != nil {
		h.fail("implementation seen: %v", ierr)
	}
	want, err := h.w.Confirm(o.machine, o.agent, mv.Entries[:n])
	if err != nil {
		h.fail("model seen: %v", err)
	}
	for i := range want {
		if res[i].Confirmed != want[i] {
			h.fail("page seen %s: implementation confirmed=%v (%s), the model %v",
				h.key(reads[i].Key), res[i].Confirmed, res[i].Reason, want[i])
		}
	}
}

func pageBudget(n int) int { return MinInboxBytes + 170*(n-1) }

func (h *harness) read(o op) {
	h.t.Helper()
	ctx := context.Background()
	s := h.sims[o.machine]
	var me []delivery.Entry
	var ie []Entry
	var err error
	what := "skipped"
	if o.n == 0 {
		mid, iid, ok := h.target(o.target)
		if !ok {
			return
		}
		what = "thread view"
		var root string
		if err := s.st.View(ctx, func(rd *store.Reader) error {
			x, ok, err := rd.Record(diffRoom, iid)
			if ok {
				root = x.Record.Fields().Thread
			}
			return err
		}); err != nil {
			h.t.Fatal(err)
		}
		if root == "" {
			me = h.w.Thread(o.machine, mid)
			ie, err = s.m.Thread(ctx, diffRoom, iid)
		} else {
			me = h.w.Branch(o.machine, mid)
			ie, err = s.m.Branch(ctx, diffRoom, iid)
		}
	} else {
		me = h.w.Skipped(o.machine, o.agent)
		ie, err = s.m.Skipped(ctx, diffRoom, o.agent)
	}
	if err != nil {
		h.fail("implementation %s: %v", what, err)
	}
	h.sameEntries(what+" read by "+string(o.machine)+"/"+o.agent, me, ie)
	if err := h.w.Showed(o.machine, o.agent, me); err != nil {
		h.fail("model showed: %v", err)
	}
	if err := s.m.Showed(ctx, diffRoom, o.agent, ie, false); err != nil {
		h.fail("implementation showed: %v", err)
	}
}

func (h *harness) register(s *sim) {
	h.t.Helper()
	if h.registered(s.name, lateAgent) {
		return
	}
	if err := h.w.Register(s.name, lateAgent); err != nil {
		h.fail("model register: %v", err)
	}
	if _, err := s.m.Register(context.Background(), lateAgent); err != nil {
		h.fail("register: %v", err)
	}
	s.agents = append(s.agents, lateAgent)
	if len(h.sims) > 1 {
		h.c.lateRegs++
	}
	start, got := map[streamKey]int64{}, map[streamKey]int64{}
	ss := h.streams(s)
	err := s.st.View(context.Background(), func(rd *store.Reader) error {
		u, err := s.m.unadmitted(rd)
		if err != nil {
			return err
		}
		for _, st := range ss {
			if st.Contig > 0 && !u[[2]string{diffRoom, st.Author}] {
				start[streamKey{st.Author, st.Epoch}] = st.Contig
			}
		}
		cs, err := rd.Cursors(lateAgent, diffRoom)
		for _, c := range cs {
			if c.Pos != c.Early || c.Early > c.Start {
				return fmt.Errorf("cursor %+v", c)
			}
			got[streamKey{c.Author, c.Epoch}] = c.Start
		}
		return err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	if fmt.Sprint(got) != fmt.Sprint(start) {
		h.fail("registered at %v, want the current end %v", got, start)
	}
}

func (h *harness) pull(puller, server delivery.MachineID, noText bool) {
	h.t.Helper()
	if puller == server {
		return
	}
	if _, err := h.w.Pull(puller, server, delivery.PullOpt{NoText: noText}); err != nil {
		h.fail("model pull: %v", err)
	}
	ctx := context.Background()
	p, s := h.sims[puller], h.sims[server]
	at := diffBase.Add(time.Duration(h.w.Now) * time.Hour)
	note := func(to, from *sim) {

		known := map[string]map[string]int64{}
		for _, st := range append(h.streams(from), h.streams(to)...) {
			if known[st.Author] == nil {
				known[st.Author] = map[string]int64{}
			}
		}
		for _, st := range h.streams(from) {

			if st.Contig > 0 && !strings.HasPrefix(st.Epoch, "ff") {
				known[st.Author][st.Epoch] = st.Contig
			}
		}
		if _, err := to.st.Exchange(ctx, diffRoom, 0, func(tx *store.Tx) error {
			for a, k := range known {
				if err := tx.NoteKnown(diffRoom, from.m.ID, a, k, at); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			h.t.Fatal(err)
		}
	}
	note(s, p)
	srv := h.all(s)
	put := func(x store.Held) store.Outcome {
		r := x.Record
		if noText || x.Reason != store.ReasonLive {
			r = r.WithoutBody()
		}
		v, err := r.Verified(testKeys)
		if err != nil {
			h.t.Fatal(err)
		}
		out, err := p.st.PutRecord(ctx, v, store.PutOpts{Now: p.m.now(), MayRead: true})
		if err != nil {
			h.t.Fatal(err)
		}
		if out == store.OutcomeStored && (noText || x.Reason != store.ReasonLive) && !store.TextExpired(v.Fields().Created, p.m.now()) {
			if k := v.Fields().Kind; k == core.KindMessage || k == core.KindReplace {
				h.c.missing++
			}
		}
		return out
	}
	for _, x := range h.all(p) {
		if x.Reason == store.ReasonMissing && !noText {
			if y, ok := srv[x.Record.ID()]; ok && y.Reason == store.ReasonLive {
				if put(y) == store.OutcomeRepaired {
					h.c.repaired++
				}
			}
		}
	}
	byPos := map[streamKey][]store.Held{}
	for _, x := range srv {
		f := x.Record.Fields()
		k := streamKey{x.Record.Author(), f.Epoch}
		byPos[k] = append(byPos[k], x)
	}
	for k := range byPos {
		slices.SortFunc(byPos[k], func(a, b store.Held) int { return int(a.Record.Fields().Seq - b.Record.Fields().Seq) })
	}
	for progress := true; progress; {
		progress = false
		have := map[streamKey]int64{}
		for _, st := range h.streams(p) {
			have[streamKey{st.Author, st.Epoch}] = st.Contig
		}
		for k, xs := range byPos {
			for _, x := range xs {
				if x.Record.Fields().Seq <= have[k] {
					continue
				}
				if put(x) != store.OutcomeStored {
					break
				}
				progress = true
			}
		}
	}
	note(p, s)
	h.prune(p)
}

func (h *harness) streams(s *sim) []store.Stream {
	var ss []store.Stream
	if err := s.st.View(context.Background(), func(rd *store.Reader) (err error) {
		ss, err = rd.Streams(diffRoom)
		return err
	}); err != nil {
		h.t.Fatal(err)
	}
	return ss
}

func (h *harness) all(s *sim) map[string]store.Held {
	out := map[string]store.Held{}
	now := s.m.now()
	err := s.st.View(context.Background(), func(rd *store.Reader) error {
		ss, err := rd.Streams(diffRoom)
		if err != nil {
			return err
		}
		und, err := s.m.undecided(rd)
		if err != nil {
			return err
		}
		for _, st := range ss {
			hs, err := rd.RecordsFromN(diffRoom, st.Author, st.Epoch, 1, 1<<20)
			if err != nil {
				return err
			}
			for _, x := range hs {
				if (x.Reason == store.ReasonLive || x.Reason == store.ReasonMissing && !und[[2]string{diffRoom, st.Author}]) &&
					store.TextExpired(x.Record.Fields().Created, now) {
					x.Reason = store.ReasonExpired
				}
				out[x.Record.ID()] = x
			}
		}
		return nil
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}

func (h *harness) inject(s *sim, o op) {
	h.t.Helper()
	ctx := context.Background()
	f := core.RecordFields{Room: diffRoom, Seq: 1, Agent: "zed", Created: s.m.now()}
	key := s.key
	_, msg, okMsg := h.target(o.target)
	rep, okRep := pick(h.reps, o.target)
	switch o.n {
	case injBadHandled:
		if !okMsg {
			return
		}
		t, ok := h.all(s)[msg]
		if !ok {
			return
		}

		f.Agent = ""
		for _, a := range s.agents {
			x := h.keepOne(t)
			if relevant(x, s.m.ID, a) && !store.CanHandle(x.f, x.author, s.m.ID, a) {
				f.Agent = a
				break
			}
		}
		if f.Agent == "" {
			return
		}
		f.Kind, f.Ref = core.KindHandled, msg
	case injBadThread:
		if !okMsg {
			return
		}
		t, ok := h.all(s)[msg]
		if !ok {
			return
		}
		right := t.Record.Fields().Thread
		if right == "" {
			right = msg
		}
		for _, m := range h.msgs {
			if id := h.pair[m]; id != right {
				f.Thread = id
			}
		}
		if f.Thread == "" {
			return
		}

		f.Kind, f.Parent, f.Text = core.KindMessage, msg, "wrong thread"
		f.To = []core.Addressee{{Node: s.m.ID, Agent: "zed"}}
	case injWithdrawOther:
		if !okMsg {
			return
		}
		key, f.Kind, f.Ref = h.foreign, core.KindWithdraw, msg
	case injWithdrawReplace:
		if !okRep {
			return
		}
		f.Kind, f.Ref = core.KindWithdraw, rep
	case injReplaceReplace:
		if !okRep {
			return
		}
		f.Kind, f.Ref, f.Version, f.Text = core.KindReplace, rep, 1, "never shown"
	case injHandledReplace:
		if !okRep {
			return
		}
		f.Kind, f.Ref = core.KindHandled, rep
	}
	h.c.injected++
	f.Epoch = fmt.Sprintf("ff%014x", h.c.injected)
	r, err := core.NewRecord(key, f)
	if err != nil {
		h.t.Fatal(err)
	}
	v, err := r.Verified(testKeys)
	if err != nil {
		h.t.Fatal(err)
	}
	out, err := s.st.PutRecord(ctx, v, store.PutOpts{Now: s.m.now(), MayRead: true})
	if err != nil || out != store.OutcomeStored {
		h.fail("inject: %s %v", out, err)
	}
	h.injected[v.ID()] = true
	h.label[v.ID()] = "inj"
}

func (h *harness) advance(d delivery.Time) {
	h.w.Advance(d)
	if d > delivery.Hour {
		for _, n := range h.order {
			if h.px == nil || !h.px.asleep[n] {
				h.prune(h.sims[n])
			}
		}
	}
}

// glance reads every inbox of a machine while its clock is wrong for a moment,
// which is over before anything is pruned. The model says what is right after.
func (h *harness) glance(s *sim, off delivery.Time) {
	h.t.Helper()
	m := h.w.Machine(s.name)
	m.Skew += off
	defer func() { m.Skew -= off }()
	for _, a := range s.agents {
		v, err := s.m.Inbox(h.t.Context(), diffRoom, a)
		if err != nil {
			h.fail("glance: %v", err)
		}
		cold, err := inboxWithoutIndex(h.t.Context(), s.m, diffRoom, a)
		if err != nil {
			h.fail("glance: %v", err)
		}
		if got, want := h.implListing(v), h.implListing(cold); !slices.Equal(got, want) {
			h.fail("%s/%s, clock off: with the index\n  %s\nwithout\n  %s", s.name, a, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
		}
	}
}

func (h *harness) keepOne(x store.Held) *rec {
	return &rec{wire: x.Record, effect: x.Effect, f: x.Record.Fields(), id: x.Record.ID(), author: x.Record.Author(), reason: x.Reason}
}

func (h *harness) prune(s *sim) {
	if err := s.m.Prune(context.Background()); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) reopen(s *sim, from string) {
	if err := s.st.Close(); err != nil {
		h.t.Fatal(err)
	}
	if from != "" {
		copyDB(h.t, from, s.path)
	}
	st, err := store.OpenTest(s.path)
	if err != nil {
		h.t.Fatal(err)
	}
	s.st = st
	h.start(s, nil)
	h.prune(s)
}

func epochHex(e uint64) string { return fmt.Sprintf("%016x", e) }

func (h *harness) inbox(m delivery.MachineID, agent string) (delivery.View, InboxView) {
	h.t.Helper()
	mv, err := h.w.Inbox(m, agent)
	if err != nil {
		h.fail("model inbox: %v", err)
	}
	iv, err := h.sims[m].m.Inbox(context.Background(), diffRoom, agent)
	if err != nil {
		h.fail("implementation inbox %s/%s: %v", m, agent, err)
	}
	h.sameEntries("inbox "+string(m)+"/"+agent, mv.Entries, iv.Entries)
	var mw, iw []string
	for _, g := range mv.Waiting {
		reason, at, since := WaitGap, "", ""
		switch {
		case g.Link:
			reason = WaitLink
		case g.Text:
			reason = WaitText
			at = fmt.Sprintf("%s.%s.%d", g.At.Stream.Author, epochHex(g.At.Stream.Epoch), g.At.Seq)
		default:
			since = fmt.Sprint(int64(g.Since + h.skewAt(m, g.Since)))
		}
		mw = append(mw, fmt.Sprintf("%s.%s have=%d known=%d %s %s %s", g.Stream.Author, epochHex(g.Stream.Epoch), g.Have, g.Known, reason, at, since))
	}
	for _, g := range iv.Waiting {
		at, since := "", ""
		if g.Reason == WaitText {
			x := h.held(h.sims[m], g.At)
			f := x.Record.Fields()
			at = fmt.Sprintf("%s.%s.%d", h.nodes[x.Record.Author()], f.Epoch, f.Seq)
		}
		if g.Reason == WaitGap {
			since = fmt.Sprint(int64(g.Since.Sub(diffBase) / time.Hour))
		}
		iw = append(iw, fmt.Sprintf("%s.%s have=%d known=%d %s %s %s", h.nodes[g.Author], g.Epoch, g.Have, g.Known, g.Reason, at, since))
	}
	sort.Strings(mw)
	sort.Strings(iw)
	if h.px != nil && h.px.gapsUnknown[m] {
		mw = h.px.knownGaps(h, mw, iw)
	}
	if !slices.Equal(mw, iw) {
		h.fail("waiting %s/%s:\nmodel %v\nimplementation %v", m, agent, mw, iw)
	}
	return mv, iv
}

func (h *harness) id(s string) string {
	if s == "" {
		return ""
	}
	if l, ok := h.label[s]; ok {
		return l
	}
	return "unknown:" + s
}

func (h *harness) key(k string) string {
	if strings.HasPrefix(k, "x:") {
		return "x:" + h.id(k[2:])
	}
	return h.id(k)
}

var modelKind = map[delivery.EntryKind]string{
	delivery.Shown: EntryMessage, delivery.WithdrawnNotice: EntryWithdrawn, delivery.ReplacedNotice: EntryReplaced,
	delivery.ExpiredNotice: EntryExpired, delivery.VoidedNotice: EntryVoided,
}

var modelParent = map[delivery.ParentState]string{
	delivery.NoParent: "", delivery.ParentHere: ParentHere, delivery.ParentMissing: ParentMissing,
	delivery.ParentExpired: ParentExpired, delivery.ParentWithdrawn: ParentWithdrawn,
}

func (h *harness) modelEntry(e delivery.Entry) string {
	return fmt.Sprintf("%s key=%s rec=%s msg=%s from=%s text=%q ver=%s parent=%s thread=%s ps=%s created=%d late=%v removed=%v at=%s.%s.%d",
		modelKind[e.Kind], h.key(e.Key), h.id(string(e.Record)), h.id(string(e.Message)), e.From,
		e.Text, h.id(string(e.Version)), h.id(string(e.Parent)), h.id(string(e.Thread)), modelParent[e.ParentIs],
		e.Created, e.Late, e.AuthorRemoved, e.Pos.Stream.Author, epochHex(e.Pos.Stream.Epoch), e.Pos.Seq)
}

func (h *harness) implEntry(e Entry) string {
	d := e.Created.Sub(diffBase)
	created := fmt.Sprintf("%dh", d/time.Hour)
	if d%time.Hour == 0 {
		created = fmt.Sprint(int64(d / time.Hour))
	}

	from := e.From
	if e.Kind != EntryMessage && e.ChangedBy != "" {
		from = e.ChangedBy
	}
	agent, _, _ := strings.Cut(from, "@")
	return fmt.Sprintf("%s key=%s rec=%s msg=%s from=%s/%s text=%q ver=%s parent=%s thread=%s ps=%s created=%s late=%v removed=%v at=%s.%s.%d",
		e.Kind, h.key(e.Key), h.id(e.Record), h.id(e.ID), h.nodes[e.FromNode], agent,
		e.Text, h.id(e.Version), h.id(e.Parent), h.id(e.Thread), e.ParentState,
		created, e.Late, e.AuthorRemoved, h.nodes[e.FromNode], e.Epoch, e.Seq)
}

func (h *harness) sameEntries(what string, ms []delivery.Entry, is []Entry) {
	h.t.Helper()
	var a, b []string
	for _, e := range ms {
		a = append(a, h.modelEntry(e))
	}
	for _, e := range is {
		b = append(b, h.implEntry(e))
	}
	if !slices.Equal(a, b) {
		h.fail("%s differs:\nmodel:\n  %s\nimplementation:\n  %s", what, strings.Join(a, "\n  "), strings.Join(b, "\n  "))
	}
}

var modelReason = map[delivery.Reason]string{
	delivery.Live: store.ReasonLive, delivery.Expired: store.ReasonExpired, delivery.Withdrawn: store.ReasonWithdrawn,
	delivery.NotAdmitted: store.ReasonNotAdmitted, delivery.Missing: store.ReasonMissing,
}

func (h *harness) compare() {
	h.t.Helper()
	ctx := context.Background()
	for _, n := range h.order {
		s := h.sims[n]
		if h.px != nil && h.px.asleep[n] {
			continue
		}
		if now := s.m.now(); now.After(s.latest) {
			s.latest = now
		}
		for _, a := range s.agents {
			_, iv := h.inbox(n, a)
			ms := h.w.Skipped(n, a)
			is, err := s.m.Skipped(ctx, diffRoom, a)
			if err != nil {
				h.fail("skipped: %v", err)
			}
			h.sameEntries("skipped "+string(n)+"/"+a, ms, is)
			fromStart := h.inboxFromStart(s, a)
			if !slices.Equal(fromStart, h.implListing(iv)) {
				h.fail("%s/%s: walking from the start gives\n  %s\nfrom the cursors\n  %s", n, a,
					strings.Join(fromStart, "\n  "), strings.Join(h.implListing(iv), "\n  "))
			}
		}
		for _, mid := range h.msgs {
			iid := h.pair[mid]
			mt := h.w.Thread(n, mid)
			it, err := s.m.Thread(ctx, diffRoom, iid)
			if err != nil {
				h.fail("thread: %v", err)
			}
			h.sameEntries("thread "+h.id(iid)+" on "+string(n), mt, it)
			mb := h.w.Branch(n, mid)
			ib, err := s.m.Branch(ctx, diffRoom, iid)
			if err != nil {
				h.fail("branch: %v", err)
			}
			h.sameEntries("branch "+h.id(iid)+" on "+string(n), mb, ib)
		}
		held := h.all(s)
		for id := range held {
			if _, ok := h.implPair[id]; !ok && !h.injected[id] {
				h.fail("%s holds %s, which nobody wrote", n, h.id(id))
			}
		}
		for _, x := range h.writes {
			st := h.w.Status(n, x.model)
			got, ok := held[x.impl]
			if st.Saved != ok {
				h.fail("%s: model holds %s %v, implementation %v", n, h.id(x.impl), st.Saved, ok)
			}
			if ok && modelReason[st.Dropped] != got.Reason && !(h.px != nil && h.px.undecided(h, n, x, modelReason[st.Dropped], got.Reason)) {
				h.fail("%s: %s is %s in the model, %s in the implementation", n, h.id(x.impl), modelReason[st.Dropped], got.Reason)
			}
			if ok && h.px != nil {
				h.px.sameCopies(h, n, x, st.Copies)
			}
		}
		if s.m.PruneDue() {
			h.prune(s)
		}
	}
}

func (h *harness) implListing(v InboxView) []string {
	var out []string
	for _, e := range v.Entries {
		out = append(out, h.implEntry(e))
	}
	for _, w := range v.Waiting {
		out = append(out, fmt.Sprintf("wait %+v", w))
	}
	return out
}

func (h *harness) inboxFromStart(s *sim, agent string) []string {
	var v InboxView
	err := s.m.view(context.Background(), diffRoom, func(rv *roomView) error {
		rv.mail = new(mailIndex) // decides every record again
		g, err := rv.agent(agent)
		if err != nil {
			return err
		}
		// A post that lapsed and was passed stays gone if the clock is set back,
		// and an edit of it is told if it was shown.
		for k, pos := range g.cursor {
			for n := g.early[k] + 1; n <= pos; n++ {
				r, _, err := rv.readAt(new(roomMail), k, n, false)
				if err != nil {
					return err
				}
				if r == nil {
					continue
				}
				then := roomView{now: s.latest}
				if then.lapsed(agent, r) {
					g.keys[r.id] = true
					reads, err := g.readsOf(r.id)
					if err != nil {
						return err
					}
					if shown := g.receipts[r.id]; shown != "" {
						g.byMsg[r.id] = append(reads, store.Read{Key: r.id, Version: shown, Msg: r.id})
					}
				}
			}
		}
		g.cursor = copyCursor(g.early)
		v.Entries, v.Waiting, err = rv.listing(g, agent, nil)
		return err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return h.implListing(v)
}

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
