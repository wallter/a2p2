package node

// One agent's reading state: its cursors and heads, its confirmations,
// and the texts and parents a view renders.

import (
	"slices"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// ---- one agent's reading state ----

// agentState is one agent's cursors and heads, with its confirmations read
// on demand through the store's indexes, plus those Seen is adding.
type agentState struct {
	rd     *store.Reader
	agent  string
	room   string
	cursor map[streamKey]int64
	start  map[streamKey]int64
	// early is where the agent's time began for messages addressed to it,
	// at or below start (store.Cursor.Early; inTime).
	early   map[streamKey]int64
	heads   map[string][]string
	keys    map[string]bool // cached confirmation by key
	byMsg   map[string][]store.Read
	pending map[string]store.Read
	// level is how closely the agent follows the room, and skip the
	// messages a level change marked skipped (levels.go).
	level string
	skip  map[string]bool
	// receipts: what full inbox listings showed the agent and it has not
	// confirmed, key -> version (store/shown.go).
	receipts map[string]string
}

func copyCursor(c map[streamKey]int64) map[streamKey]int64 {
	out := make(map[streamKey]int64, len(c))
	for k, n := range c {
		out[k] = n
	}
	return out
}

func copyHeads(h map[string][]string) map[string][]string {
	out := make(map[string][]string, len(h))
	for k, ids := range h {
		out[k] = slices.Clone(ids)
	}
	return out
}

func (v *roomView) agent(agent string) (*agentState, error) {
	cs, err := v.rd.Cursors(agent, v.room)
	if err != nil {
		return nil, err
	}
	g := &agentState{rd: v.rd, agent: agent, room: v.room, cursor: map[streamKey]int64{}, start: map[streamKey]int64{},
		early: map[streamKey]int64{}, keys: map[string]bool{}, byMsg: map[string][]store.Read{}, pending: map[string]store.Read{}}
	for _, c := range cs {
		k := streamKey{c.Author, c.Epoch}
		g.cursor[k], g.start[k], g.early[k] = c.Pos, c.Start, c.Early
	}
	if g.heads, err = v.rd.ReadHeads(agent, v.room); err != nil {
		return nil, err
	}
	if g.level, err = v.rd.Level(agent, v.room); err != nil {
		return nil, err
	}
	if g.skip, err = v.rd.Skips(agent, v.room); err != nil {
		return nil, err
	}
	if g.receipts, err = v.rd.Receipts(agent, v.room); err != nil {
		return nil, err
	}
	return g, nil
}

// primeUnread fills only negative lookups for the batch just loaded.
// decide still applies the full visibility, expiry and ordering rules,
// and confirmed checks pending confirmations before consulting keys.
func (v *roomView) primeUnread(g *agentState, k streamKey, start int64) error {
	var ids []string
	for i := range walkBatch {
		r := v.byPos[k][start+int64(i)]
		if r == nil {
			break
		}
		if r.f.Kind == core.KindMessage && relevant(r, v.self, g.agent) && g.inTime(r, v.self) && !g.keptOut(r) {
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

// confirmed reports whether the agent confirmed key.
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

// seenVersion is the model's seenMsg[msg]: whether the agent confirmed
// msg's text (its own entry, or a replaced notice of it), and the newest
// held version it confirmed. Confirmations only move to newer versions,
// since Seen accepts only what Inbox shows now.
func (v *roomView) seenVersion(g *agentState, msg string) (bool, *rec, error) {
	rs, err := g.readsOf(msg)
	if err != nil {
		return false, nil, err
	}
	saw := false
	var best *rec
	for _, r := range rs {
		if r.Version == "" { // notices without text: expired, withdrawn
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

// newer says whether text version a supersedes b: the higher version wins,
// then the higher id. The message itself is version 0 [R7].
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

// currentText is a message's text with the newest replacement held applied.
// wait names a replacement whose text is missing here. A replacement whose
// text expired still counts: when it is the newest, ver is it and its
// reason is expired, and the views show the message as expired and
// edited, never an earlier text as current (an author could otherwise date
// a replacement to expire minutes after it arrives and so erase the
// edited mark). The delivery model's currentText has the same rule.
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

func (v *roomView) parentState(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	h, err := v.get(p)
	if err != nil {
		return "", err
	}
	switch {
	case h == nil || h.reason == store.ReasonMissing || h.reason == store.ReasonNotAdmitted:
		return ParentMissing, nil
	case h.reason == store.ReasonWithdrawn:
		return ParentWithdrawn, nil
	case h.reason == store.ReasonExpired:
		return ParentExpired, nil
	}
	return ParentHere, nil
}
