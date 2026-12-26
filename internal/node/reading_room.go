// One room as a single read transaction sees it: opening that view, its members
// and streams, and whose messages stay hidden or are not yet decided.

package node

import (
	"context"
	"slices"
	"sort"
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
	first    map[streamKey]*store.StreamStart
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
		first: map[streamKey]*store.StreamStart{}, byID: map[string]*rec{}, absent: map[string]bool{},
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
		if s.First != nil {
			v.first[k] = s.First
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
		if fa != nil && !fa.Created.Equal(fb.Created) {
			return fa.Created.Before(fb.Created)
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
