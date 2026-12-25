package node

import (
	"context"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

// The agent sessions open on this computer (D229). Another package asks the
// harnesses; here each session gets the a2p2 agent that it goes by. Nothing of
// it is stored, and asking is no use of a session.

type SessionState string

const (
	SessionWorking    SessionState = "working"
	SessionIdle       SessionState = "idle"
	SessionPermission SessionState = "waiting: permission"
	SessionQuestion   SessionState = "waiting: question"
	SessionUnknown    SessionState = "unknown"
)

// LiveSession is one session. Its texts come from the harness: escape them
// before you show them.
type LiveSession struct {
	Harness string       `json:"harness"`
	ID      string       `json:"id"`
	Folder  string       `json:"folder,omitempty"`
	Name    string       `json:"name,omitempty"`
	Model   string       `json:"model,omitempty"`
	Started time.Time    `json:"started,omitzero"`
	State   SessionState `json:"state"`
	Doing   string       `json:"doing,omitempty"` // what it waits for

	// ByFolder: the harness does not tell its MCP servers which session calls,
	// so only the folder says which agent it is.
	ByFolder bool `json:"-"`

	Agent    string `json:"agent,omitempty"` // the ID to write to
	CanWrite bool   `json:"can_write"`
	WhyNot   string `json:"why_not,omitempty"` // with what to tell the session, if that helps
}

// SessionNote says in a few words why sessions of a harness may be missing.
type SessionNote struct {
	Harness string `json:"harness"`
	Text    string `json:"text"`
}

type LiveSessions struct {
	Sessions []LiveSession `json:"sessions"`
	Notes    []SessionNote `json:"notes,omitempty"`
}

// LiveSessions lists the open sessions with their agents.
func (s *Surface) LiveSessions(ctx context.Context) (LiveSessions, error) {
	if s.live == nil {
		return LiveSessions{}, userErr("this daemon does not list sessions")
	}
	found, err := s.live(ctx)
	if err != nil {
		return LiveSessions{}, err
	}
	out := LiveSessions{Sessions: append([]LiveSession{}, found.Sessions...), Notes: found.Notes} // found is shared
	ids := make([]string, len(out.Sessions))
	for i, at := range out.Sessions {
		ids[i] = at.Harness + ":" + at.ID
	}
	labels, err := s.m.st.SessionLabels(ctx, ids)
	if err != nil {
		return LiveSessions{}, err
	}
	agents, err := s.m.st.Agents(ctx)
	if err != nil {
		return LiveSessions{}, err
	}
	users := map[string]int{}
	for i := range out.Sessions {
		at := &out.Sessions[i]
		label := labels[ids[i]]
		if at.ByFolder {
			label, at.WhyNot = s.folderLabel(agents, at)
		}
		if label != "" && !IsPerson(label) {
			at.Agent = s.agentID(label, s.m.ID)
			users[at.Agent]++
		} else if at.WhyNot == "" {
			at.WhyNot = "it has not used a2p2; tell it: take a name with a2p2 whoami"
		}
	}
	for i := range out.Sessions {
		at := &out.Sessions[i]
		if at.CanWrite = users[at.Agent] == 1; users[at.Agent] > 1 {
			at.WhyNot = "several open sessions share its name; tell it: take another name with a2p2 whoami"
		}
	}
	return out, nil
}

// folderLabel is the one agent in use that its harness registered in the
// session's folder.
func (s *Surface) folderLabel(agents []store.Agent, at *LiveSession) (label, whyNot string) {
	dir := cleanDir(at.Folder)
	here := slices.DeleteFunc(slices.Clone(agents), func(a store.Agent) bool {
		return dir == "" || a.Harness != at.Harness || a.Cwd != dir
	})
	switch here = inUse(here, s.m.now()); len(here) {
	case 0:
		return "", ""
	case 1:
		return here[0].Label, ""
	}
	return "", "several agents use its folder"
}
