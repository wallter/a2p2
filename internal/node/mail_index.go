// What a walk of the inbox can skip: for each agent and room, in memory, which
// positions of a stream it has decided and which of those can still matter.
// When that holds is written in docs/design/06a-inbox.md ("Skipping what holds
// nothing for the reader").

package node

import (
	"math/bits"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// mailIndexMax bounds the index, in bytes. An agent in 50 rooms with 5,000
// records in 100 streams takes about 40 KB.
const mailIndexMax = 4 << 20

// What a room and a stream take beside their words, estimated.
const (
	roomMailSize   = 256
	streamMailSize = 256
	mailWordSize   = 16
)

type mailIndex struct {
	mu    sync.Mutex
	rooms map[mailKey]*roomMail
	size  int
}

type mailKey struct{ agent, room string }

type roomMail struct {
	index   *mailIndex
	gen     int64
	version int64 // of the agent's reading state, when the idle positions were decided
	silent  int64 // the sum of the stream lengths when a walk found nothing, or -1
	streams map[streamKey]*streamMail
	size    int
	keptOut keptOut
}

// keptOut is how many unread messages the agent's level and skips kept out of
// the room when it had this size.
type keptOut struct {
	known bool
	n     int
	size  store.RoomSize
	until time.Time // when the first of the texts ends, if not zero
}

// streamMail has a bit of each kind for the positions of a stream from the
// first one noted on, 64 to a word.
type streamMail struct {
	from  int64 // the number of the first word
	words []mailWord
}

type mailWord struct {
	never uint64 // the header says the record is not for the agent
	idle  uint64 // nothing until the agent's reading state changes
}

// openMail returns what is known of the agent's mail in the room of v as of the
// version, held for the caller alone until it calls done.
func (v *roomView) openMail(agent string, version int64) (m *roomMail, done func()) {
	x, key := v.mail, mailKey{agent, v.room}
	x.mu.Lock()
	if m = x.rooms[key]; m == nil || m.gen != v.gen {
		m = &roomMail{index: x, gen: v.gen, version: version, silent: -1, streams: map[streamKey]*streamMail{}}
		if v.gen != 0 { // else no room was loaded
			x.put(key, m)
		}
	}
	if m.version != version {
		m.version, m.silent, m.keptOut = version, -1, keptOut{}
		for _, s := range m.streams {
			for i := range s.words {
				s.words[i].idle = 0
			}
		}
	}
	return m, x.mu.Unlock
}

func (x *mailIndex) put(key mailKey, m *roomMail) {
	x.drop(key)
	if x.rooms == nil {
		x.rooms = map[mailKey]*roomMail{}
	}
	x.rooms[key] = m
	x.reserve(m, roomMailSize)
}

func (x *mailIndex) drop(key mailKey) {
	if m := x.rooms[key]; m != nil {
		x.size -= m.size
		delete(x.rooms, key)
	}
}

// reserve makes room for n more bytes of m, by forgetting other rooms, before
// they are allocated. It reports false if m alone would pass the limit.
func (x *mailIndex) reserve(m *roomMail, n int) bool {
	if m.size+n > mailIndexMax {
		return false
	}
	for k, other := range x.rooms {
		if x.size+n <= mailIndexMax {
			break
		}
		if other != m {
			x.drop(k)
		}
	}
	x.size += n
	m.size += n
	return true
}

// note keeps that the position is never for the agent, or idle. Without space
// it does not, and the position is read again.
func (m *roomMail) note(k streamKey, n int64, idle bool) {
	s := m.streams[k]
	if s == nil {
		if !m.index.reserve(m, streamMailSize) {
			return
		}
		s = &streamMail{from: n / 64}
		m.streams[k] = s
	}
	w := n / 64
	if !m.cover(s, w) {
		return
	}
	if idle {
		s.words[w-s.from].idle |= 1 << (n % 64)
	} else {
		s.words[w-s.from].never |= 1 << (n % 64)
	}
}

// cover extends s to the word w. A walk goes up, so it leaves a quarter free there.
func (m *roomMail) cover(s *streamMail, w int64) bool {
	from, end := min(s.from, w), max(s.from+int64(len(s.words)), w+1)
	if from == s.from && end-from <= int64(cap(s.words)) {
		s.words = s.words[:end-from]
		return true
	}
	size := end - from
	size += size / 4
	if size > mailIndexMax/mailWordSize || !m.index.reserve(m, int(size-int64(cap(s.words)))*mailWordSize) {
		return false
	}
	words := make([]mailWord, end-from, size)
	copy(words[s.from-from:], s.words)
	s.from, s.words = from, words
	return true
}

// silentAt is the sum of the stream lengths at which the room held nothing for
// the agent, or -1 if that is not known or its reading state changed since.
func (x *mailIndex) silentAt(rd *store.Reader, agent, room string) int64 {
	version := rd.ReadingVersion(agent, room)
	x.mu.Lock()
	defer x.mu.Unlock()
	if m := x.rooms[mailKey{agent, room}]; m != nil && m.version == version {
		return m.silent
	}
	return -1
}

func (v *roomView) keptOutAt(agent string, size store.RoomSize) (int, bool) {
	version := v.rd.ReadingVersion(agent, v.room)
	v.mail.mu.Lock()
	defer v.mail.mu.Unlock()
	m := v.mail.rooms[mailKey{agent, v.room}]
	if m == nil || m.version != version || !m.keptOut.known || m.keptOut.size != size ||
		!m.keptOut.until.IsZero() && !v.now.Before(m.keptOut.until) {
		return 0, false
	}
	return m.keptOut.n, true
}

func (v *roomView) noteKeptOut(g *agentState, size store.RoomSize, n int) {
	if v.expiry.clockOnly {
		return // a clock set back gives a text back
	}
	m, done := v.openMail(g.agent, g.version)
	defer done()
	m.keptOut = keptOut{known: true, n: n, size: size, until: v.expiry.next}
}

// next is the first position from n on that has to be read: one not decided,
// and with idle also an idle one.
func (m *roomMail) next(k streamKey, n int64, idle bool) int64 {
	s := m.streams[k]
	if s == nil {
		return n
	}
	for {
		i := n/64 - s.from
		if i < 0 || i >= int64(len(s.words)) {
			return n
		}
		skip := s.words[i].never
		if !idle {
			skip |= s.words[i].idle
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
		m.note(h.stream(), h.f.Seq, false)
		return true, nil
	}
	if !sure {
		return false, nil
	}
	idle, err := v.idle(g, agent, h)
	if idle && err == nil {
		m.note(h.stream(), h.f.Seq, true)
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
	// What ended by the clock alone is live again, or awaited, if that is set back.
	if g.keptOut(h) && !h.late && (h.reason == store.ReasonLive || !core.MarkedForEveryone(h.f.Text)) {
		return true, nil
	}
	unread, err := v.unconfirmed(g, agent, h)
	return !unread, err
}

// linksPassed reports whether pos has passed what the author's stream goes on from.
func linksPassed(author string, first *store.StreamStart, pos map[streamKey]int64) bool {
	if first != nil {
		for _, l := range first.Links {
			if pos[streamKey{author, l.Epoch}] < l.Seq {
				return false
			}
		}
	}
	return true
}
