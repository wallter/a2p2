// What a walk of the inbox can skip: for each agent and room, in memory, which
// positions of a stream it has decided and which of those can still matter.
// When that holds is written in docs/design/06a-inbox.md ("Skipping what holds
// nothing for the reader").

package node

import (
	"math/bits"
	"sync"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// mailIndexMax bounds the index, in bytes as mailSize estimates them. An agent
// in 50 rooms with 5,000 records in 100 streams takes about 40 KB.
const mailIndexMax = 4 << 20

type mailIndex struct {
	mu    sync.Mutex
	rooms map[mailKey]*roomMail
	size  int
}

type mailKey struct{ agent, room string }

type roomMail struct {
	gen     int64
	version int64 // of the agent's reading state, when the idle positions were decided
	silent  int64 // the sum of the stream lengths when a walk found nothing, or -1
	streams map[streamKey]*streamMail
	size    int
}

// streamMail has a bit for each position of a stream; bit 0 is unused.
type streamMail struct {
	never bitmap // its header says it is not for the agent
	idle  bitmap // nothing until the agent's reading state changes
}

type bitmap []uint64

func (b bitmap) word(i int64) uint64 {
	if i < int64(len(b)) {
		return b[i]
	}
	return 0
}

func (b *bitmap) set(n int64) {
	if short := int(n/64) + 1 - len(*b); short > 0 {
		*b = append(*b, make(bitmap, short)...)
	}
	(*b)[n/64] |= 1 << (n % 64)
}

func mailSize(m *roomMail) int {
	size := 256
	for _, s := range m.streams {
		size += 256 + 8*(cap(s.never)+cap(s.idle))
	}
	return size
}

// openMail returns what is known of the agent's mail in the room of v, held for
// the caller alone until it calls done.
func (v *roomView) openMail(agent string) (m *roomMail, done func()) {
	x, key := v.mail, mailKey{agent, v.room}
	version := v.rd.ReadingVersion(agent, v.room)
	x.mu.Lock()
	if m = x.rooms[key]; m == nil || m.gen != v.gen {
		m = &roomMail{gen: v.gen, version: version, silent: -1, streams: map[streamKey]*streamMail{}}
	}
	if m.version != version {
		m.version, m.silent = version, -1
		for _, s := range m.streams {
			clear(s.idle)
		}
	}
	return m, func() {
		x.keep(key, m)
		x.mu.Unlock()
	}
}

func (x *mailIndex) keep(key mailKey, m *roomMail) {
	if m.gen == 0 {
		return // not a held room
	}
	if old := x.rooms[key]; old != nil {
		x.size -= old.size
	}
	if x.rooms == nil {
		x.rooms = map[mailKey]*roomMail{}
	}
	m.size = mailSize(m)
	x.rooms[key] = m
	x.size += m.size
	for k, old := range x.rooms {
		if x.size <= mailIndexMax {
			break
		}
		delete(x.rooms, k)
		x.size -= old.size
	}
}

// silentAt is the sum of the stream lengths at which the room held nothing for
// the agent, or -1 if that is not known or its reading state changed since.
func (v *roomView) silentAt(agent string) int64 {
	version := v.rd.ReadingVersion(agent, v.room)
	v.mail.mu.Lock()
	defer v.mail.mu.Unlock()
	if m := v.mail.rooms[mailKey{agent, v.room}]; m != nil && m.version == version {
		return m.silent
	}
	return -1
}

// next is the first position from n on that has to be read: one not decided,
// and with idle also an idle one.
func (m *roomMail) next(k streamKey, n int64, idle bool) int64 {
	s := m.streams[k]
	if s == nil {
		return n
	}
	for {
		skip := s.never.word(n / 64)
		if !idle {
			skip |= s.idle.word(n / 64)
		}
		if left := ^skip >> (n % 64); left != 0 {
			return n + int64(bits.TrailingZeros64(left))
		}
		n = (n/64 + 1) * 64
	}
}

// batch lists the positions to read from n on, which next returned.
func (m *roomMail) batch(k streamKey, n, end int64, idle bool) []int64 {
	out := make([]int64, 0, min(walkBatch, end-n+1))
	for ; n <= end && len(out) < walkBatch; n = m.next(k, n+1, idle) {
		out = append(out, n)
	}
	return out
}

func (m *roomMail) at(k streamKey) *streamMail {
	s := m.streams[k]
	if s == nil {
		s = new(streamMail)
		m.streams[k] = s
	}
	return s
}

// neverFor reports whether the signed header alone says that r is nothing for
// the agent.
func neverFor(r *rec, self, agent string) bool {
	return r.f.Kind == core.KindHandled || r.f.Kind == core.KindMessage && !relevant(r, self, agent)
}

// settle notes a record that decide made no entry of and that waits for
// nothing, and reports whether later walks can skip it. Before a commit (sure
// is false) what the agent confirms may still be undone.
func (v *roomView) settle(m *roomMail, g *agentState, agent string, h *rec, sure bool) (bool, error) {
	if neverFor(h, v.self, agent) {
		m.at(h.stream()).never.set(h.f.Seq)
		return true, nil
	}
	if !sure {
		return false, nil
	}
	idle, err := v.idle(g, agent, h)
	if idle && err == nil {
		m.at(h.stream()).idle.set(h.f.Seq)
	}
	return idle, err
}

func (v *roomView) idle(g *agentState, agent string, h *rec) (bool, error) {
	if h.f.Kind != core.KindMessage {
		saw, seen, err := v.seenVersion(g, h.f.Ref)
		if err != nil {
			return false, err
		}
		if saw {
			told, err := g.confirmed(h.id)
			return told || h.f.Kind == core.KindReplace && seen != nil && !newer(h, seen), err
		}
		shown, err := v.shownVersion(g, h.f.Ref)
		return shown == "", err
	}
	if !g.inTime(h, v.self) || h.reason == store.ReasonWithdrawn {
		return true, nil
	}
	// Text that ended by the clock alone comes back if the clock is set back.
	if g.keptOut(h) && (h.reason == store.ReasonLive || !core.MarkedForEveryone(h.f.Text)) {
		return true, nil
	}
	unread, err := v.unconfirmed(g, agent, h)
	return !unread, err
}

// linksPassed reports whether pos has passed what the record links to.
func linksPassed(h *rec, pos map[streamKey]int64) bool {
	if h != nil {
		for _, l := range h.f.Links {
			if pos[streamKey{h.author, l.Epoch}] < l.Seq {
				return false
			}
		}
	}
	return true
}
