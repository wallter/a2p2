package node

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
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
		if err := s.st.WriteDates(context.Background()); err != nil {
			h.t.Fatal(err)
		}
		copyDB(h.t, s.path, cs.path)
		st, err := store.OpenTest(cs.path)
		if err != nil {
			h.t.Fatal(err)
		}
		cs.st = st
		c.start(cs, s.m.out)
		cs.m.parted = maps.Clone(s.m.parted)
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
