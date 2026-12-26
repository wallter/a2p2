package node

import (
	"context"
	"strings"

	"github.com/wallter/a2p2/internal/store"
)

// Confirming what an agent was shown: by Seen, or by its reply to it.

func (m *Machine) Seen(ctx context.Context, room, agent string, reads []store.Read) ([]SeenResult, error) {
	res, _, err := m.seen(ctx, room, agent, reads, false)
	return res, err
}

// seen also says how many posts whose time ended unread the cursors passed.
// With settles the person answered the messages, or put them away.
func (m *Machine) seen(ctx context.Context, room, agent string, reads []store.Read, settles bool) (results []SeenResult, older int, err error) {
	if err := checkAgent(agent); err != nil {
		return nil, 0, err
	}
	if m.setAside != nil {
		if err := m.setAside(room); err != nil {
			return nil, 0, err
		}
	}
	if err := m.pruneIfDue(ctx); err != nil {
		return nil, 0, err
	}
	now := m.now()
	var expiredByClock bool
	err = m.st.Seen(ctx, agent, room, func(rd *store.Reader) (p store.SeenPlan, err error) {
		v := m.newView(rd, room, now)
		defer func() { expiredByClock = v.expiry.clockOnly }()
		if err := v.load(); err != nil {
			return p, err
		}
		if err := v.requireAgent(agent); err != nil {
			return p, err
		}
		g, err := v.agent(agent)
		if err != nil {
			return p, err
		}
		g.settles = settles
		p, results, err = v.planSeen(g, agent, reads)
		older = g.lapsed
		return p, err
	})
	if expiredByClock {
		m.pruneDue.Store(true)
	}
	return results, older, err
}

// answered confirms the message p for the agent that replies to it, in the
// transaction that writes the reply. It does so only if p is mail for the agent
// and any view gave the agent its current version, ver, whole.
func (v *roomView) answered(agent string, p *rec, ver string) error {
	if ver == "" || agent == HumanLabel || !relevant(p, v.self, agent) { // Surface.answered settles the person's mail
		return nil
	}
	if shown, err := v.rd.ShownVersion(agent, v.room, p.id, ver); err != nil || !shown {
		return err
	}
	if cut, err := v.cutTexts(agent); err != nil || cut.lacks(p.id, ver, false) {
		return err
	}
	g, err := v.agent(agent)
	if err != nil {
		return err
	}
	key := p.id
	if saw, _, err := v.seenVersion(g, p.id); err != nil {
		return err
	} else if saw {
		key = ver // an edit of a message already confirmed is an entry of its own
	}
	if done, err := g.confirmed(key); err != nil || done {
		return err
	}
	g.receipts[key] = ver // it may have been shown in another view than the inbox
	plan, _, err := v.planSeen(g, agent, []store.Read{{Key: key, Version: ver}})
	if err != nil {
		return err
	}
	return v.rd.SeenWithWrite(agent, plan)
}

func (v *roomView) planSeen(g *agentState, agent string, reads []store.Read) (p store.SeenPlan, results []SeenResult, err error) {
	reads, shared, err := v.fullVersions(g, reads)
	if err != nil {
		return p, nil, err
	}
	byKey, err := v.confirmationItems(g, agent, reads)
	if err != nil {
		return p, nil, err
	}
	cut, err := v.cutTexts(agent)
	if err != nil {
		return p, nil, err
	}
	heads, err := v.rd.ReadHeads(agent, v.room)
	if err != nil {
		return p, nil, err
	}
	before := copyCursor(g.cursor)
	touched := map[string]bool{}
	var open map[string]inboxItem
	if agent == HumanLabel {
		if open, p.Closed, err = v.openQuestions(); err != nil {
			return p, nil, err
		}
	}
	results = make([]SeenResult, len(reads))
	for i, r := range reads {
		results[i] = SeenResult{Key: r.Key, Version: r.Version}
		item := byKey[r.Key]
		listed, receipt := g.receipts[r.Key]
		q := open[r.Key]
		switch {
		case q.h != nil && q.ver.id == r.Version && g.settles:
			results[i].Confirmed = true
			p.Closed = append(p.Closed, r.Key)
			continue
		case q.h != nil && q.ver.id == r.Version:
			results[i].Reason = SeenWaits
			continue
		case shared[i] != nil:
			results[i].Reason, results[i].Full = SeenAmbiguous, shared[i]
			continue
		case !receipt:
			done, ok, err := v.rd.Read(agent, v.room, r.Key)
			if err != nil {
				return p, nil, err
			}
			results[i].Reason = SeenNotShown
			if ok && strings.HasPrefix(done.Version, r.Version) {
				results[i].Reason = SeenAlready
			}
			continue
		case listed != "" && listed != r.Version && r.Version == r.Key:
			results[i].Reason = SeenVersionChanged // an edit of it was shown since
			continue
		case item.h == nil || listed != r.Version:
			results[i].Reason = SeenNotShown
			continue
		case cut.lacks(r.Key, r.Version, true):
			results[i].Reason = SeenCut
			continue
		case item.read().Version != r.Version:
			results[i].Reason = SeenVersionChanged
			continue
		}
		results[i].Confirmed = true
		read := item.read()
		if agent == HumanLabel {
			_, waits, err := v.question(item)
			if err != nil {
				return p, nil, err
			}
			if waits && !g.settles {
				results[i].Confirmed, results[i].Reason = false, SeenWaits
				p.Open = append(p.Open, read)
			} else {
				p.Closed = append(p.Closed, read.Msg)
			}
		}
		g.confirm(read)
		p.Reads = append(p.Reads, read)
		h, err := v.get(item.h.id)
		if err != nil {
			return p, nil, err
		}
		if h != nil {
			if _, err := v.addHead(heads, h); err != nil {
				return p, nil, err
			}
			touched[h.author] = true
		}
	}
	g.lapsed = 0
	pos, _, err := v.walk(g, agent, nil)
	if err != nil {
		return p, nil, err
	}
	p.Heads = map[string][]string{}
	for a := range touched {
		p.Heads[a] = heads[a]
	}
	for s, n := range pos {
		if before[s] != n {
			p.Cursors = append(p.Cursors, store.Cursor{Author: s.author, Epoch: s.epoch, Start: g.start[s], Pos: n, Early: g.early[s]})
		}
	}
	return p, results, nil
}
