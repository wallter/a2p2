package node

import (
	"context"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type streamKey struct{ author, epoch string }

type rec struct {
	wire   *core.Record
	effect string
	f      core.RecordFields
	id     string
	author string
	reason string
	late   bool // expired by the clock alone while its text is missing: that may still come
}

func (r *rec) stream() streamKey { return streamKey{r.author, r.f.Epoch} }

type roomView struct {
	keepHook func()
	mail     *mailIndex
	rd       *store.Reader
	room     string
	self     string
	now      time.Time
	streams  []store.Stream
	contig   map[streamKey]int64
	first    map[streamKey]*rec
	byID     map[string]*rec
	absent   map[string]bool
	byPos    map[streamKey]map[int64]*rec
	byRef    map[string][]*rec
	expiry   inboxExpiry

	parentLines map[*rec]string

	members map[string]store.RoomMember

	hiddenAuthors bool

	front     readFront
	undecided map[string]bool

	gen int64
}

func (v *roomView) undecidedAuthor(author string) bool {
	if v.front.Unknown {
		return true
	}
	if v.front.All || len(v.front.From[author]) == 0 {
		return false
	}
	if u, ok := v.undecided[author]; ok {
		return u
	}
	u, err := headsMissing(v.rd, v.room, author, v.front.From[author])
	if err != nil {
		u = true
	}
	if v.undecided == nil {
		v.undecided = map[string]bool{}
	}
	v.undecided[author] = u
	return u
}

func (v *roomView) unseeded(g *agentState, k streamKey) (bool, error) {
	if _, ok := g.cursor[k]; ok {
		return false, nil
	}
	if v.front.Unknown {
		return true, nil
	}
	for _, head := range v.front.From[k.author] {
		h, err := v.get(head)
		if err != nil {
			return false, err
		}
		if h == nil || h.author != k.author {
			return true, nil
		}
	}
	return false, nil
}

func (v *roomView) hidden(author string) bool {
	return v.members != nil && author != v.self && !v.members[author].Admitted
}

func (v *roomView) removed(author string) bool {
	return v.members != nil && !v.members[author].Member
}

func (m *Machine) newView(rd *store.Reader, room string, now time.Time) *roomView {
	var front readFront
	if m.fronts != nil {
		front = m.fronts()[room]
	}
	return &roomView{keepHook: m.keepHook, mail: &m.mail, rd: rd, room: room, self: m.ID, now: now, front: front, contig: map[streamKey]int64{},
		first: map[streamKey]*rec{}, byID: map[string]*rec{}, absent: map[string]bool{},
		byPos: map[streamKey]map[int64]*rec{}, byRef: map[string][]*rec{}}
}

func (m *Machine) view(ctx context.Context, room string, fn func(*roomView) error) error {
	return m.viewWith(ctx, room, (*roomView).load, fn)
}

func (m *Machine) viewWith(ctx context.Context, room string, load, fn func(*roomView) error) error {
	return m.readView(ctx, room, func(v *roomView) error {
		if err := load(v); err != nil {
			return err
		}
		return fn(v)
	})
}

func (m *Machine) readView(ctx context.Context, room string, fn func(*roomView) error) error {
	now := m.now()
	return m.st.View(ctx, func(rd *store.Reader) error {
		v := m.newView(rd, room, now)
		defer func() {
			if v.expiry.clockOnly {
				m.pruneDue.Store(true)
			}
		}()
		return fn(v)
	})
}

func (v *roomView) requireAgent(agent string) error {
	return requireRegistered(v.rd, agent)
}

func requireRegistered(rd *store.Reader, agent string) error {
	if err := checkAgent(agent); err != nil {
		return err
	}
	ok, err := rd.Registered(agent)
	if err == nil && !ok {
		err = ErrUnknownAgent
	}
	return err
}

func (v *roomView) loadMembers() error {
	ms, err := v.rd.RoomMembers(v.room)
	if err != nil {
		return err
	}
	if len(ms) > 0 {
		v.members = map[string]store.RoomMember{}
		for _, m := range ms {
			v.members[m.Node] = m
		}
	}
	return nil
}

func (v *roomView) loadForEntries() error {
	gen, err := v.rd.RoomGen(v.room)
	if err != nil {
		return err
	}
	v.gen = gen
	return v.loadMembers()
}

func (v *roomView) load() error {
	if err := v.loadForEntries(); err != nil {
		return err
	}
	return v.loadStreams()
}

func (v *roomView) loadStreams() error {
	ss, err := v.rd.Streams(v.room)
	if err != nil {
		return err
	}
	for _, s := range ss {
		k := streamKey{s.Author, s.Epoch}
		v.contig[k] = s.Contig
		if s.First.Record != nil {
			v.first[k] = v.keep(s.First)
		}
	}
	sort.SliceStable(ss, func(i, j int) bool {
		a, b := ss[i], ss[j]
		if a.Author != b.Author {
			return a.Author < b.Author
		}
		fa, fb := v.first[streamKey{a.Author, a.Epoch}], v.first[streamKey{b.Author, b.Epoch}]
		if (fa == nil) != (fb == nil) {
			return fb == nil
		}
		if fa != nil && !fa.f.Created.Equal(fb.f.Created) {
			return fa.f.Created.Before(fb.f.Created)
		}
		return a.Epoch < b.Epoch
	})
	v.streams = slices.DeleteFunc(ss, func(s store.Stream) bool {
		if v.hidden(s.Author) {
			v.hiddenAuthors = true
			return true
		}
		return false
	})
	return nil
}

func (v *roomView) keep(h store.Held) *rec {
	return v.cache(store.ReadRecord{ID: h.Record.ID(), Author: h.Record.Author(), Fields: h.Record.Fields(), Reason: h.Reason, Effect: h.Effect}, h.Record)
}

func (v *roomView) cacheMessage(h store.ReadRecord, referenced bool) *rec {
	x := v.cache(h, nil)
	if !referenced {
		v.byRef[x.id] = nil
	}
	return x
}

func (v *roomView) cache(h store.ReadRecord, wire *core.Record) *rec {
	if v.keepHook != nil {
		v.keepHook()
	}
	if r := v.byID[h.ID]; r != nil {
		if wire != nil {
			r.wire = wire
		}
		return r
	}
	r := &rec{wire: wire, effect: h.Effect, f: h.Fields, id: h.ID, author: h.Author, reason: h.Reason}
	if r.reason == store.ReasonLive || r.reason == store.ReasonMissing && !v.undecidedAuthor(r.author) {
		if store.TextExpired(r.f.Created, v.now) {
			r.late = r.reason == store.ReasonMissing
			r.reason = store.ReasonExpired
			v.expiry.clockOnly = true
		} else {
			v.expiry.merge(inboxExpiry{next: r.f.Created.Add(store.Retention)})
		}
	}
	v.byID[r.id] = r
	k := r.stream()
	if v.byPos[k] == nil {
		v.byPos[k] = map[int64]*rec{}
	}
	v.byPos[k][r.f.Seq] = r
	return r
}

func (v *roomView) get(id string) (*rec, error) {
	if id == "" || v.absent[id] {
		return nil, nil
	}
	if r := v.byID[id]; r != nil {
		if v.hidden(r.author) {
			return nil, nil
		}
		return r, nil
	}
	h, ok, err := v.rd.Record(v.room, id)
	if err != nil || !ok {
		v.absent[id] = err == nil
		return nil, err
	}
	if r := v.keep(h); !v.hidden(r.author) {
		return r, nil
	}
	return nil, nil
}

const walkBatch = 32

// readAt returns the record at n. If that is not read yet it reads a batch of
// those that m says are to be read, and returns their positions too.
func (v *roomView) readAt(m *roomMail, k streamKey, n int64, idle bool) (*rec, []int64, error) {
	if n < 1 || n > v.contig[k] {
		return nil, nil, nil
	}
	if r := v.byPos[k][n]; r != nil {
		return r, nil, nil
	}
	batch := m.batch(k, n, v.contig[k], idle)
	hs, err := v.rd.ReadStream(v.room, k.author, k.epoch, batch)
	if err != nil {
		return nil, nil, err
	}
	for _, h := range hs {
		v.cache(h, nil)
	}
	return v.byPos[k][n], batch, nil
}

func (v *roomView) at(k streamKey, n int64, batch int) (*rec, error) {
	if n < 1 || n > v.contig[k] {
		return nil, nil
	}
	if r := v.byPos[k][n]; r != nil && r.wire != nil {
		return r, nil
	}
	hs, err := v.rd.RecordsFromN(v.room, k.author, k.epoch, n, batch)
	if err != nil {
		return nil, err
	}
	for _, h := range hs {
		v.keep(h)
	}
	return v.byPos[k][n], nil
}

func (v *roomView) refs(id string) ([]*rec, error) {
	if rs, ok := v.byRef[id]; ok {
		return rs, nil
	}
	hs, err := v.rd.ReadRefs(v.room, id)
	if err != nil {
		return nil, err
	}
	rs := make([]*rec, 0, len(hs))
	for _, h := range hs {
		if r := v.cache(h, nil); !v.hidden(r.author) {
			rs = append(rs, r)
		}
	}
	v.byRef[id] = rs
	return rs, nil
}

func (v *roomView) counted(id string, k core.Kind) ([]*rec, error) {
	rs, err := v.refs(id)
	if err != nil {
		return nil, err
	}
	var out []*rec
	for _, r := range rs {
		if r.f.Kind == k && r.effect == store.EffectOK {
			out = append(out, r)
		}
	}
	return out, nil
}

func (v *roomView) descends(a, b *rec) bool {
	if a.author != b.author || a.id == b.id {
		return false
	}
	if a.f.Epoch == b.f.Epoch {
		return b.f.Seq < a.f.Seq
	}
	first := v.first[a.stream()]
	if first == nil || len(first.f.Links) == 0 {
		return false
	}

	for _, link := range first.f.Links {
		if link.Epoch == b.f.Epoch && link.Seq >= b.f.Seq {
			return true
		}
	}
	positions := make(map[string]int64)
	v.includeHistory(positions, a)
	return b.f.Seq <= positions[b.f.Epoch]
}

func (v *roomView) includeHistory(positions map[string]int64, h *rec) {
	if positions[h.f.Epoch] > 0 {
		positions[h.f.Epoch] = max(positions[h.f.Epoch], h.f.Seq)
		return
	}
	positions[h.f.Epoch] = h.f.Seq
	todo := []string{h.f.Epoch}
	for len(todo) > 0 {
		epoch := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		first := v.first[streamKey{h.author, epoch}]
		if first == nil {
			continue
		}
		for _, link := range first.f.Links {
			if positions[link.Epoch] == 0 {
				todo = append(todo, link.Epoch)
			}
			positions[link.Epoch] = max(positions[link.Epoch], link.Seq)
		}
	}
}

func (v *roomView) ownHeads(author string) ([]core.Link, error) {
	covered := make(map[string]bool)
	for k, first := range v.first {
		if k.author != author {
			continue
		}
		for _, link := range first.f.Links {

			if link.Seq == v.contig[streamKey{author, link.Epoch}] {
				covered[link.Epoch] = true
			}
		}
	}
	var out []core.Link
	for _, s := range v.streams {
		if s.Author != author || s.Contig == 0 || covered[s.Epoch] {
			continue
		}
		r, err := v.at(streamKey{author, s.Epoch}, s.Contig, 1)
		if err != nil {
			return nil, err
		}
		out = append(out, core.Link{Epoch: s.Epoch, Seq: s.Contig, ID: r.id})
	}
	slices.SortFunc(out, func(a, b core.Link) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}
