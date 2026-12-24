// Which name a session of a harness goes by (D208): one name and one inbox,
// whatever calls: its MCP tools, its shell commands or its hooks.

package node

import (
	"context"
	"sync"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

// Session is what a program knows of the harness session it runs in.
type Session struct {
	ID string `json:"id,omitempty"` // "<harness>:<id>"
	// Process is the harness's process. It links the IDs that one session has
	// after another.
	Process string `json:"process,omitempty"`
	// Shared: the harness's MCP server learns the ID too. So a session without a
	// name here has none at all.
	Shared bool `json:"shared,omitempty"`
	// Stale: ID may be an old one, so a newer one of Process counts.
	Stale bool `json:"stale,omitempty"`
}

// How a registration names its session. Without one, a label holds for the
// caller only.
const (
	NameSet   = "set"   // the label is the session's name from now on
	NameFirst = "first" // the same, unless the session has a chosen name
)

// Registration is who a program is and where it runs.
type Registration struct {
	Harness, Label, Cwd string
	Shell               bool // take the agent of the folder Cwd (D200)
	Session             Session
	Name                string
}

type Registered struct {
	store.Agent
	NewHere bool `json:"new_here,omitempty"` // no agent was in the shell's folder
	Named   bool `json:"named,omitempty"`    // the session got this name now

	// Before is the name it had until now, if that stays: its mail and the
	// answers to what it sent go there.
	Before       string `json:"before,omitempty"`
	BeforeUnread int    `json:"before_unread,omitempty"`
}

// SessionName is the session a program is in now, and its name if it has one.
type SessionName struct {
	ID     string `json:"id"`
	Label  string `json:"label,omitempty"`
	Chosen bool   `json:"chosen,omitempty"` // and not only made from the folder
}

const maxRemembered = 1024 // processes, and sessions told of mail

// sessionMemory is what the daemon need not remember over a restart.
type sessionMemory struct {
	mu   sync.Mutex
	id   map[string]string            // the session of each process
	told map[string]map[string]string // the unread mail a hook has said, by session
}

// RegisterIn registers the agent a program acts as: the label it gives, else
// the name of its session, else the automatic one. The harness's MCP server,
// which starts with the session, gives that to the session.
func (s *Surface) RegisterIn(ctx context.Context, r Registration) (out Registered, err error) {
	at, err := s.session(ctx, r.Session, r.Shell)
	if err != nil {
		return out, err
	}
	explicit := r.Label != ""
	if !explicit {
		r.Label = at.Label
	} else if r.Name == NameFirst {
		// For this call only: a sub-agent shares the session of its parent, and
		// an agent of another harness is not the caller.
		a, found, err := s.m.st.AgentByID(ctx, s.agentID(core.CleanLabel(r.Label), s.m.ID))
		if err != nil {
			return out, err
		}
		other := found && a.Harness != CLIHarness && a.Harness != core.CleanLabel(r.Harness)
		if other || at.Chosen && at.Label != r.Label {
			r = Registration{Harness: CLIHarness, Label: r.Label}
		}
	}
	if r.Shell {
		out.Agent, out.NewHere, err = s.RegisterShell(ctx, r.Harness, r.Label, r.Cwd, r.Session.Shared)
	} else {
		out.Agent, err = s.Register(ctx, r.Harness, r.Label, r.Cwd)
	}
	names := explicit && r.Name != "" && !IsPerson(out.Label)
	if err != nil || at.ID == "" || out.Label == at.Label && (at.Chosen || !names) || !names && (explicit || r.Shell) {
		return out, err
	}
	if err := s.m.hookAt("session:name"); err != nil {
		return out, err
	}
	name := s.m.st.NameSession
	if r.Name == NameFirst {
		name = s.m.st.OfferSessionName
	}
	if err := name(ctx, at.ID, out.Label, names, s.m.now()); err != nil {
		return out, err
	}
	if now, err := s.nameOf(ctx, at.ID); err != nil || now.Label != out.Label {
		return out, err // named by another call meanwhile
	}
	out.Named = names
	if at.Label == "" { // Codex and agy do not tell a server at its start
		at.Label = LabelOf(r.Harness, "", r.Cwd)
	}
	if at.Label != out.Label {
		out.Before, out.BeforeUnread, err = s.leave(ctx, at)
	}
	return out, err
}

// leave ends the use of a session's former name. An automatic one that did
// nothing yet goes, since nobody would read its mail; what comes later waits for
// the next session with that name. A used one, or one with mail, is reported.
func (s *Surface) leave(ctx context.Context, was SessionName) (string, int, error) {
	id := s.agentID(was.Label, s.m.ID)
	if _, found, err := s.m.st.AgentByID(ctx, id); err != nil || !found {
		return "", 0, err
	}
	u, err := s.Unread(ctx, id, "", false)
	if err != nil {
		return "", 0, err
	}
	if u.ToYou == 0 && !was.Chosen {
		if s.Listening(was.Label) { // another session waits under it
			return "", 0, nil
		}
		if gone, err := s.m.st.ForgetUnused(ctx, s.m.ID, id, was.Label); gone || err != nil {
			return "", 0, err
		}
	}
	return was.Label, u.ToYou, nil
}

// SessionName answers which name the session q goes by.
func (s *Surface) SessionName(ctx context.Context, q Session) (SessionName, error) {
	return s.session(ctx, q, false)
}

// SessionAgents finds the agent a hook acts for: that of the label, else of its
// session. Only for a session without a name it looks at the folder (AgentsFor).
func (s *Surface) SessionAgents(ctx context.Context, harness, label, cwd string, q Session) (as []store.Agent, chosen bool, err error) {
	at, err := s.session(ctx, q, true)
	if err != nil {
		return nil, false, err
	}
	if label != "" || at.Label == "" {
		as, err = s.AgentsFor(ctx, harness, label, cwd, q.Shared)
		return as, false, err
	}
	a, found, err := s.m.st.AgentByID(ctx, s.agentID(at.Label, s.m.ID))
	if err == nil && !found { // another session of the folder gave the name up
		a, err = s.Register(ctx, harness, at.Label, cwd)
	}
	if err != nil {
		return nil, false, err
	}
	return []store.Agent{a}, at.Chosen, nil
}

// session finds the session q is in now. With follow, one that comes after
// another in a process and has no name takes over the name: Claude Code gives a
// session a new ID at /clear. A program that starts does not follow, since its
// process may have the number of one that is long gone.
func (s *Surface) session(ctx context.Context, q Session, follow bool) (SessionName, error) {
	id, before := s.sessions.current(q)
	at, err := s.nameOf(ctx, id)
	if err != nil || !follow || at.Label != "" || before == "" || before == id {
		return at, err
	}
	was, err := s.nameOf(ctx, before)
	if err != nil || was.Label == "" {
		return at, err
	}
	if err := s.m.hookAt("session:follow"); err != nil {
		return at, err
	}
	if err := s.m.st.OfferSessionName(ctx, id, was.Label, was.Chosen, s.m.now()); err != nil {
		return at, err
	}
	return s.nameOf(ctx, id)
}

func (s *Surface) nameOf(ctx context.Context, id string) (SessionName, error) {
	if id == "" {
		return SessionName{}, nil
	}
	label, chosen, err := s.m.st.SessionName(ctx, id, s.m.now())
	return SessionName{ID: id, Label: label, Chosen: chosen}, err
}

// current is the ID of the session q is in, and the one its process had before.
func (m *sessionMemory) current(q Session) (id, before string) {
	if q.ID == "" || q.Process == "" {
		return q.ID, ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	before = m.id[q.Process]
	if q.Stale && before != "" {
		return before, before
	}
	if m.id == nil || len(m.id) >= maxRemembered {
		m.id = map[string]string{}
	}
	m.id[q.Process] = q.ID
	return q.ID, before
}

// News reports whether a hook has something to say to who: unread mail that it
// has not said before.
func (s *Surface) News(who string, unread []store.Read) bool {
	m := &s.sessions
	m.mu.Lock()
	defer m.mu.Unlock()
	now, news := make(map[string]string, len(unread)), false
	for _, r := range unread {
		version, told := m.told[who][r.Key]
		news = news || !told || version != r.Version
		now[r.Key] = r.Version
	}
	if m.told == nil || len(m.told) >= maxRemembered {
		m.told = map[string]map[string]string{}
	}
	m.told[who] = now
	return news
}
