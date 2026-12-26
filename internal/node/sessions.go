// Which name a session of a harness goes by (D208): one name and one inbox,
// whatever calls: its MCP tools, its shell commands or its hooks.

package node

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
)

// Session is what a program knows of the harness session it runs in.
type Session struct {
	ID string `json:"id,omitempty"` // "<harness>:<id>"
	// Process is the harness's process. It links the IDs that one session has
	// after another.
	Process string `json:"process,omitempty"`
	// Server is the number of the harness's MCP server for the session, where
	// Process is not known. It ends with the session.
	Server int `json:"server,omitempty"`
	// Shared: the harness's MCP server learns the ID too. So a session without a
	// name here has none at all.
	Shared bool `json:"shared,omitempty"`
	// Stale: ID may be an old one, so a newer one of Process counts.
	Stale bool `json:"stale,omitempty"`
}

// Registration is who a program is and where it runs.
type Registration struct {
	Harness, Label, Cwd string
	Shell               bool // take the agent of the folder Cwd (D200)
	Session             Session
	// Names: the label is the session's name from now on. Else it holds for this
	// caller only: a sub-agent has the session of its parent.
	Names bool
}

type Registered struct {
	store.Agent
	NewHere bool `json:"new_here,omitempty"` // no agent was in the shell's folder
	Named   bool `json:"named,omitempty"`    // the session got this name now

	// Before is the name it had until now, if that stays: its mail and the
	// answers to what it sent go there.
	Before       string `json:"before,omitempty"`
	BeforeUnread int    `json:"before_unread,omitempty"`
	// Unnamed: the caller took a label of its own in a session that has only the
	// automatic name. Said once for each label.
	Unnamed bool `json:"unnamed,omitempty"`
	// AlsoUsed says that another session went by the name lately, or for an
	// automatic one that another open session has it, and what to do.
	AlsoUsed string `json:"also_used,omitempty"`
}

// SessionName is the session a program is in now, and its name if it has one.
type SessionName struct {
	ID     string `json:"id"`
	Label  string `json:"label,omitempty"`
	Chosen bool   `json:"chosen,omitempty"` // and not only made from the folder
}

const (
	maxRemembered = 1024 // of each map in sessionMemory

	// sameNameFor is how long after its last call or hook a session may still be
	// open, so that taking its name is worth a word.
	sameNameFor = 12 * time.Hour
)

// sessionMemory is what the daemon need not remember over a restart.
type sessionMemory struct {
	mu     sync.Mutex
	id     map[string]string            // the session of each process
	told   map[string]map[string]string // the unread mail a hook has said, by session
	used   map[string]sessionUse        // by session
	pid    map[string]int               // of each session: its harness's process, or its MCP server's
	alive  func(pid int) bool           // nil: not known
	hinted map[string]bool              // sessions and labels for which Unnamed was said
	naming sync.Mutex                   // one session at a time takes an automatic name
}

type sessionUse struct {
	label     string
	since, at time.Time // when it took the label, and its last call
}

func noteIn[V any](m *map[string]V, key string, v V) {
	if *m == nil || len(*m) >= maxRemembered {
		*m = map[string]V{}
	}
	(*m)[key] = v
}

// RegisterIn registers the agent a program acts as: the label it gives, else
// the name of its session, else the automatic one. The harness's MCP server,
// which starts with the session, gives that to the session.
func (s *Surface) RegisterIn(ctx context.Context, r Registration) (out Registered, err error) {
	explicit := r.Label != ""
	own := explicit && !r.Names
	at, err := s.session(ctx, r.Session, r.Shell || own)
	if err != nil {
		return out, err
	}
	if !explicit {
		r.Label = at.Label
	}
	if r.Label == "" && at.ID != "" && r.Session.Shared {
		s.sessions.naming.Lock() // until others can see which name this one has
		defer s.sessions.naming.Unlock()
		if at, err = s.ownName(ctx, r, at); err != nil {
			return out, err
		}
		r.Label = at.Label
	}
	if r.Shell {
		out.Agent, out.NewHere, err = s.RegisterShell(ctx, r.Harness, r.Label, r.Cwd, r.Session.Shared)
	} else {
		out.Agent, err = s.Register(ctx, r.Harness, r.Label, r.Cwd)
	}
	if err != nil || at.ID == "" {
		return out, err
	}
	if own {
		out.Unnamed = !at.Chosen && at.Label != out.Label && s.sessions.first(at.ID+" "+out.Label)
		return out, nil
	}
	if !explicit && !at.Chosen && r.Session.Shared { // else the list may have this one by another ID
		out.AlsoUsed = s.sharesName(ctx, at, r.Shell)
	}
	names := explicit && !IsPerson(out.Label)
	if !names && (explicit || r.Shell) {
		return out, nil
	}
	if names {
		out.AlsoUsed = s.sessions.alsoUsed(at.ID, out.Label, s.m.now())
	}
	if out.Label == at.Label && (at.Chosen || !names) {
		return out, nil
	}
	if err := s.m.hookAt("session:name"); err != nil {
		return out, err
	}
	if names {
		err = s.m.st.NameSession(ctx, at.ID, out.Label, s.m.now())
	} else {
		err = s.m.st.OfferSessionName(ctx, at.ID, out.Label, false, s.m.now())
	}
	if err != nil {
		return out, err
	}
	now, err := s.nameOf(ctx, at.ID)
	if err != nil || now.Label != out.Label {
		return out, err // named by another call meanwhile
	}
	s.sessions.use(now, s.m.now())
	out.Named = names
	if at.Label == "" { // Codex and agy do not tell a server at its start
		at.Label = LabelOf(r.Harness, "", r.Cwd)
		if r.Session.Shared && s.heldElsewhere(ctx, at.ID, at.Label) {
			return out, nil // it never had that one
		}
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
		if err == nil && label == "" && q.Shared && at.ID != "" && len(as) == 1 {
			// Without a name yet, it may not take the mail of the folder's agent
			// if that is another open session.
			s.sessions.naming.Lock()
			defer s.sessions.naming.Unlock()
			if s.heldElsewhere(ctx, at.ID, as[0].Label) {
				return nil, false, nil
			}
			// Count it for two that start together. Only the process tells a
			// second session from the next ID of the same one.
			if q.Process != "" {
				s.sessions.use(SessionName{ID: at.ID, Label: as[0].Label}, s.m.now())
			}
		}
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
func (s *Surface) session(ctx context.Context, q Session, follow bool) (at SessionName, err error) {
	id, before := s.sessions.current(q)
	s.sessions.runsIn(id, q)
	defer func() { s.sessions.use(at, s.m.now()) }()
	at, err = s.nameOf(ctx, id)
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

// use notes that a program of the session called now.
func (m *sessionMemory) use(at SessionName, now time.Time) {
	if at.Label == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.used[at.ID]
	if u.label != at.Label {
		u = sessionUse{label: at.Label, since: now}
	}
	u.at = now
	noteIn(&m.used, at.ID, u)
}

// runsIn notes the process that session id ends with.
func (m *sessionMemory) runsIn(id string, q Session) {
	pid := q.Server
	if _, n, ok := strings.Cut(q.Process, ":"); ok {
		pid, _ = strconv.Atoi(n)
	}
	if id == "" || pid <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	noteIn(&m.pid, id, pid)
}

// ended says that the process of the session is known and gone.
func (m *sessionMemory) ended(id string) bool {
	m.mu.Lock()
	pid := m.pid[id]
	m.mu.Unlock()
	return pid > 0 && m.alive != nil && !m.alive(pid)
}

// alsoUsed is a sentence if a session other than id went by the label lately.
func (m *sessionMemory) alsoUsed(id, label string, now time.Time) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var last time.Time
	for other, u := range m.used {
		if other != id && u.label == label && u.at.After(last) {
			last = u.at
		}
	}
	if last.IsZero() || now.Sub(last) > sameNameFor {
		return ""
	}
	return "another session used the name " + label + " " + display.Age(now.Sub(last)) +
		" ago. If it is still open, you share one inbox and each takes the other's mail: choose another name"
}

// first says whether it is asked about key for the first time.
func (m *sessionMemory) first(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hinted[key] {
		return false
	}
	noteIn(&m.hinted, key, true)
	return true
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
	if before != q.ID {
		delete(m.used, before) // the process has left that session
	}
	noteIn(&m.id, q.Process, q.ID)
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
	noteIn(&m.told, who, now)
	return news
}
