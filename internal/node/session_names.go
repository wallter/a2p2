// The automatic name of a further session that is open in a folder (D246): the
// plain name belongs to one open session at a time.

package node

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

const (
	// justStarted is how long a session named lately counts as open also if the
	// list does not have it: two may start together, and the list may be older.
	// One whose process is gone does not: a script runs one after another.
	justStarted = 10 * time.Second
	askOpen     = 2 * time.Second // for the list; without it names are as before

	suffixFrom, suffixTo = 4, 32 // characters of the session's ID
)

// ownName names the session at, which has no name, if another open session goes
// by the one it would get: the plain name and the end of its ID. Else at stays
// as it is. The caller holds sessions.naming.
func (s *Surface) ownName(ctx context.Context, r Registration, at SessionName) (SessionName, error) {
	plain := LabelOf(r.Harness, "", r.Cwd)
	if r.Shell { // a shell may be in a folder below that of the session
		here, project, err := s.agentsHere(ctx, r.Harness, r.Cwd, true)
		if err != nil {
			return at, err
		}
		if plain = LabelOf(r.Harness, "", project); len(here) > 0 {
			plain = inUse(here, s.m.now())[0].Label
		}
	}
	if !s.heldElsewhere(ctx, at.ID, plain) {
		return at, nil
	}
	_, id, _ := strings.Cut(at.ID, ":")
	id = strings.ReplaceAll(core.CleanLabel(id), "-", "")
	id = id[max(0, len(id)-suffixTo):]
	for n := min(suffixFrom, len(id)); n <= len(id); n++ {
		label := plain[:min(len(plain), core.MaxLabel-8-n-1)] + "-" + id[len(id)-n:]
		if s.heldElsewhere(ctx, at.ID, label) {
			continue
		}
		if err := s.m.st.OfferSessionName(ctx, at.ID, label, false, s.m.now()); err != nil {
			return at, err
		}
		now, err := s.nameOf(ctx, at.ID)
		s.sessions.use(now, s.m.now())
		return now, err
	}
	return at, nil
}

// sharesName is a sentence if another open session has the automatic name of at
// too: one that resumes keeps its name. A shell command hears it once, and the
// list is not asked for it before another session was seen with the name.
func (s *Surface) sharesName(ctx context.Context, at SessionName, shell bool) string {
	if at.Label == "" || shell && s.sessions.alsoUsed(at.ID, at.Label, s.m.now()) == "" ||
		!s.heldElsewhere(ctx, at.ID, at.Label) || shell && !s.sessions.first("shared "+at.ID+" "+at.Label) {
		return ""
	}
	return "another open session has the name " + at.Label + " too, so you share one inbox and each takes the other's mail. " +
		"Give this session a name of its own: a2p2 whoami --name NAME, or whoami {\"name\":\"NAME\"}"
}

// heldElsewhere reports whether another open session goes by the label.
func (s *Surface) heldElsewhere(ctx context.Context, id, label string) bool {
	if s.sessions.namedSince(id, label, s.m.now().Add(-justStarted)) {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, askOpen)
	defer cancel()
	open, err := s.LiveSessions(ctx)
	if err != nil {
		return s.sessions.usedSince(id, label, s.m.now().Add(-justStarted))
	}
	who := s.agentID(label, s.m.ID)
	return slices.ContainsFunc(open.Sessions, func(l LiveSession) bool {
		other := l.Harness + ":" + l.ID
		return l.Agent == who && other != id && !s.sessions.ended(other)
	})
}

// namedSince reports whether a session other than id took the label after since.
func (m *sessionMemory) namedSince(id, label string, since time.Time) bool {
	return m.byOther(id, label, func(u sessionUse) bool { return u.since.After(since) })
}

// usedSince reports whether one called by the label after since. It may be closed.
func (m *sessionMemory) usedSince(id, label string, since time.Time) bool {
	return m.byOther(id, label, func(u sessionUse) bool { return u.at.After(since) })
}

// byOther does not count the own ID of an MCP server that learns no session.
func (m *sessionMemory) byOther(id, label string, is func(sessionUse) bool) bool {
	var others []string
	m.mu.Lock()
	for other, u := range m.used {
		if other != id && !strings.Contains(other, ":mcp-") && u.label == label && is(u) {
			others = append(others, other)
		}
	}
	m.mu.Unlock()
	return slices.ContainsFunc(others, func(other string) bool { return !m.ended(other) })
}
