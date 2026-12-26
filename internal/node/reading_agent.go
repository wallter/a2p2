package node

import (
	"slices"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type agentState struct {
	rd *store.Reader
	// version is that of the reading state before any of it was read: a read
	// that is cancelled can end before a change that it would else miss.
	version int64
	agent   string
	room    string
	cursor  map[streamKey]int64
	start   map[streamKey]int64

	early   map[streamKey]int64
	keys    map[string]bool
	byMsg   map[string][]store.Read
	pending map[string]store.Read

	level string
	skip  map[string]bool

	receipts map[string]string

	// printed is how reads showed the person each message, for its questions.
	printed map[string]store.Receipt

	// settles: what is confirmed was answered or put away, not only read.
	settles bool

	// withdrawn is the withdrawal that tells the end of each message, or empty
	// if one is confirmed; for one walk.
	withdrawn map[string]string

	// lapsed is how many posts whose time ended unread the walks passed.
	lapsed int
}

func copyCursor(c map[streamKey]int64) map[streamKey]int64 {
	out := make(map[streamKey]int64, len(c))
	for k, n := range c {
		out[k] = n
	}
	return out
}

func (v *roomView) agent(agent string) (*agentState, error) {
	return v.loadAgent(agent, true)
}

func (v *roomView) loadAgent(agent string, needReceipts bool) (*agentState, error) {
	version := v.rd.ReadingVersion(agent, v.room)
	cs, err := v.rd.Cursors(agent, v.room)
	if err != nil {
		return nil, err
	}
	g := &agentState{rd: v.rd, version: version, agent: agent, room: v.room, cursor: map[streamKey]int64{}, start: map[streamKey]int64{},
		early: map[streamKey]int64{}, keys: map[string]bool{}, byMsg: map[string][]store.Read{}, pending: map[string]store.Read{}}
	for _, c := range cs {
		k := streamKey{c.Author, c.Epoch}
		g.cursor[k], g.start[k], g.early[k] = c.Pos, c.Start, c.Early
	}
	if g.level, err = v.rd.Level(agent, v.room); err != nil {
		return nil, err
	}
	if g.skip, err = v.rd.Skips(agent, v.room); err != nil {
		return nil, err
	}
	if needReceipts || g.level != store.LevelAll || len(g.skip) != 0 {
		if g.receipts, err = v.rd.Receipts(agent, v.room); err != nil {
			return nil, err
		}
	}
	return g, nil
}

func (v *roomView) primeUnread(g *agentState, k streamKey, batch []int64) error {
	var ids []string
	for _, n := range batch {
		if r := v.byPos[k][n]; r != nil && r.f.Kind == core.KindMessage && relevant(r, v.self, g.agent) && g.inTime(r, v.self) && !g.keptOut(r) {
			ids = append(ids, r.id)
		}
	}
	if len(ids) < 4 {
		return nil
	}
	plain, err := v.rd.PlainUnread(g.agent, v.room, expiredMark, ids)
	if err != nil {
		return err
	}
	for _, id := range plain {
		g.keys[id] = false
		g.keys[expiredMark+id] = false
		v.byRef[id] = nil
	}
	return nil
}

func (g *agentState) confirmed(key string) (bool, error) {
	if _, ok := g.pending[key]; ok {
		return true, nil
	}
	if confirmed, ok := g.keys[key]; ok {
		return confirmed, nil
	}
	_, ok, err := g.rd.Read(g.agent, g.room, key)
	if err == nil {
		g.keys[key] = ok
	}
	return ok, err
}

func (g *agentState) readsOf(msg string) ([]store.Read, error) {
	rs, ok := g.byMsg[msg]
	if !ok {
		var err error
		if rs, err = g.rd.ReadsOf(g.agent, g.room, msg); err != nil {
			return nil, err
		}
		g.byMsg[msg] = rs
	}
	for _, p := range g.pending {
		if p.Msg == msg {
			rs = append(slices.Clone(rs), p)
		}
	}
	return rs, nil
}

func (g *agentState) confirm(r store.Read) { g.pending[r.Key] = r }

// shownVersion is the version of a message that an inbox read last showed the
// agent and it has not confirmed, or empty.
func (v *roomView) shownVersion(g *agentState, msg string) (string, error) {
	err := v.loadReceipts(g)
	return g.receipts[msg], err
}

func (v *roomView) loadReceipts(g *agentState) (err error) {
	if g.receipts == nil {
		g.receipts, err = v.rd.Receipts(g.agent, v.room)
	}
	return err
}

func (v *roomView) seenVersion(g *agentState, msg string) (bool, *rec, error) {
	rs, err := g.readsOf(msg)
	if err != nil {
		return false, nil, err
	}
	saw := false
	var best *rec
	for _, r := range rs {
		if r.Version == "" {
			continue
		}
		saw = true
		x, err := v.get(r.Version)
		if err != nil {
			return false, nil, err
		}
		if x != nil && (best == nil || newer(x, best)) {
			best = x
		}
	}
	return saw, best, nil
}

// tellsWithdrawal: one notice tells the withdrawal of a message, however often
// its author sent it, as when the answer to the first was lost. That is the one
// the agent was shown, else the first the walk meets; none once one is confirmed.
func (v *roomView) tellsWithdrawal(g *agentState, h *rec) (bool, error) {
	teller, ok := g.withdrawn[h.f.Ref]
	if !ok {
		var err error
		if teller, err = v.withdrawalTeller(g, h); err != nil {
			return false, err
		}
		g.withdrawn[h.f.Ref] = teller
	}
	return teller == h.id, nil
}

func (v *roomView) withdrawalTeller(g *agentState, h *rec) (string, error) {
	rs, err := v.counted(h.f.Ref, core.KindWithdraw)
	if err != nil || len(rs) < 2 {
		return h.id, err
	}
	if err := v.loadReceipts(g); err != nil {
		return "", err
	}
	teller := h.id
	_, shown := g.receipts[h.id]
	for _, o := range rs {
		if seen, err := g.confirmed(o.id); err != nil || seen {
			return "", err
		}
		// One the cursor passed is not met again, so it can tell nothing.
		if _, ok := g.receipts[o.id]; ok && !shown && o.f.Seq > g.cursor[o.stream()] {
			teller, shown = o.id, true
		}
	}
	return teller, nil
}

func newer(a, b *rec) bool {
	va, vb := int64(0), int64(0)
	if a.f.Kind == core.KindReplace {
		va = a.f.Version
	}
	if b.f.Kind == core.KindReplace {
		vb = b.f.Version
	}
	if va != vb {
		return va > vb
	}
	return a.f.Kind == core.KindReplace && (b.f.Kind != core.KindReplace || a.id > b.id)
}

func (v *roomView) currentText(h *rec) (text *rec, ver *rec, wait *rec, err error) {
	text, ver = h, h
	var best *rec
	rs, err := v.counted(h.id, core.KindReplace)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, r := range rs {
		if r.reason == store.ReasonMissing {
			wait = r
		}
		if (r.reason == store.ReasonLive || r.reason == store.ReasonExpired) && (best == nil || newer(r, best)) {
			best = r
		}
	}
	if best != nil {
		text, ver = best, best
	}
	return text, ver, wait, nil
}

func (v *roomView) voided(g *agentState, visit func(inboxItem) error) error {
	if !v.hiddenAuthors {
		return nil
	}
	rs, err := v.rd.Reads(g.agent, v.room)
	if err != nil {
		return err
	}

	done := map[string]bool{}
	for _, r := range rs {
		if r.Version == "" || done[r.Msg] {
			continue
		}
		done[r.Msg] = true
		h, ok, err := v.rd.Record(v.room, r.Msg)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		x := v.keep(h)
		if !v.hidden(x.author) {
			continue
		}
		key := voidedMark + x.id
		if seen, err := g.confirmed(key); err != nil || seen {
			if err != nil {
				return err
			}
			continue
		}
		if err := visit(inboxItem{h: x, kind: EntryVoided, key: key}); err != nil {
			return err
		}
	}
	return nil
}
