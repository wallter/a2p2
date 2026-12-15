package node

// What each agent on this machine is doing (D116).
//
// Responsibility: keep one AgentStatusView per registered agent label of
// this machine, from the normalised reports the hooks make.
// Interface: Surface.ReportAgentStatus and Surface.AgentStatuses.
// Invariants: in memory only, at most MaxStatusEntries, never stored, replicated or logged; a field
// absent from a report keeps its value; only a state report moves StateAt.
// Knobs: SurfaceOpts.StatusStale and the constants below.

import (
	"context"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// Limits and defaults of the agent status.
const (
	// DefaultStatusStale is how long a "working" agent may go without a
	// state report before it is served as "unknown" (config key status_stale).
	DefaultStatusStale = 10 * time.Minute
	// EndedKept is how long an "ended" entry is kept.
	EndedKept = 24 * time.Hour
	// MaxDoingRunes, MaxLastRunes and MaxModelRunes cap the texts kept.
	MaxDoingRunes = 120
	MaxLastRunes  = 2000
	MaxModelRunes = 120
	// MaxStatusEntries bounds the entries kept; past it the one seen
	// longest ago is dropped, so the full list stays a bounded size.
	MaxStatusEntries = 256
	// SupersededKept is how many replaced session ids are remembered per
	// agent, to drop a late report from one of them.
	SupersededKept = 8
	// UsageScopeSession is the only scope of usage there is.
	UsageScopeSession = "session"
)

// The states of an agent.
const (
	StateWorking = "working"
	StateIdle    = "idle"
	StateWaiting = "waiting"
	StateEnded   = "ended"
	StateUnknown = "unknown"
)

// StatusReport is what a hook knows, normalised. A nil or empty field is
// absent and leaves the value kept; nothing is ever zeroed by a report.
type StatusReport struct {
	Agent   string // the label, as peers lists it
	Session string // the harness's session id
	State   string // one of the State constants; "" for a metric-only report
	Doing   *string
	Model   *string
	Context *ContextReport
	Usage   *UsageReport
	Last    *string // the last assistant message
}

// ContextReport is the window's use; either part may be absent.
type ContextReport struct{ Used, Limit *int64 }

// UsageReport is the session's use; any part may be absent.
type UsageReport struct {
	Input, Output *int64
	CostUSD       *float64
}

// AgentStatusView is one agent's status as served (times in ms since the epoch).
type AgentStatusView struct {
	Agent   string       `json:"agent"`
	Harness string       `json:"harness"`
	State   string       `json:"state"`
	StateAt *int64       `json:"state_at"` // null until a state is reported
	Doing   *string      `json:"doing"`
	Model   *string      `json:"model"`
	Context *ContextView `json:"context"`
	Usage   *UsageView   `json:"usage"`
	Last    *LastView    `json:"last,omitempty"`
	SeenAt  int64        `json:"seen_at"`
	// Listening: an inbox wait is open for the agent now (D117).
	Listening bool `json:"listening"`
}

// ContextView is the window's use; the page computes the percentage.
type ContextView struct {
	Used  *int64 `json:"used"`
	Limit *int64 `json:"limit"`
	At    int64  `json:"at"`
}

// UsageView is the session's use; a part never reported is null.
type UsageView struct {
	Scope   string   `json:"scope"`
	Input   *int64   `json:"input"`
	Output  *int64   `json:"output"`
	CostUSD *float64 `json:"cost_usd"`
	At      int64    `json:"at"`
}

// LastView is the last assistant message.
type LastView struct {
	Text string `json:"text"`
	At   int64  `json:"at"`
}

type agentStatusEntry struct {
	view       AgentStatusView
	session    string   // digest of the harness's session id; never served
	superseded []string // digests of the last SupersededKept replaced sessions, oldest first
}

// sessionDigest is a fixed-size stand-in for a session id of any size.
func sessionDigest(id string) string {
	if id == "" {
		return ""
	}
	return core.HashHex([]byte(id))[:32] // 16 bytes of SHA-384 (D75)
}

// AgentBoard holds the entries, in memory; safe for concurrent use. The
// daemon makes one for its process and gives it to every Surface it opens,
// so a networking change does not wipe it.
type AgentBoard struct {
	mu    sync.Mutex
	stale time.Duration
	by    map[string]*agentStatusEntry
	// listen counts the inbox waits open per agent label (D117).
	listen map[string]map[waitScope]int
}

// NewAgentBoard makes an empty board; stale <= 0 is DefaultStatusStale.
func NewAgentBoard(stale time.Duration) *AgentBoard {
	if stale <= 0 {
		stale = DefaultStatusStale
	}
	return &AgentBoard{stale: stale, by: map[string]*agentStatusEntry{}, listen: map[string]map[waitScope]int{}}
}

func validState(s string) bool {
	switch s {
	case StateWorking, StateIdle, StateWaiting, StateEnded, StateUnknown:
		return true
	}
	return false
}

// capRunes cuts s to n runes, on a rune boundary.
func capRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

func cleanLine(s string, n int) *string {
	s = strings.TrimSpace(EscapeDisplay(s))
	if s == "" {
		return nil
	}
	s = strings.Clone(capRunes(s, n)) // not a slice of the caller's large input
	return &s
}

func nonNeg[T int64 | float64](p *T) *T {
	if p == nil || *p < 0 {
		return nil
	}
	v := *p
	return &v
}

// ReportAgentStatus applies one report. A report for a label that is not a
// registered agent of this machine, or for the person, is dropped without
// an error, whatever else it holds; then a state that is not one of the
// States is refused.
func (s *Surface) ReportAgentStatus(ctx context.Context, r StatusReport) error {
	if IsPerson(r.Agent) || !core.ValidLabel(r.Agent) {
		return nil
	}
	a, found, err := s.m.st.AgentByID(ctx, s.agentID(r.Agent, s.m.ID))
	if err != nil || !found {
		return err
	}
	if r.State != "" && !validState(r.State) {
		return userErr("bad state %q", r.State)
	}
	s.board.apply(s.m.now(), a.Harness, r)
	return nil
}

func (b *AgentBoard) apply(now time.Time, harness string, r StatusReport) {
	at := now.UnixMilli()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prune(now)
	e := b.by[r.Agent]
	if e == nil {
		b.makeRoom()
		e = &agentStatusEntry{view: AgentStatusView{Agent: r.Agent, State: StateUnknown}}
		b.by[r.Agent] = e
	}
	v := &e.view
	v.Harness = harness
	if d := sessionDigest(r.Session); d != "" && d != e.session {
		if slices.Contains(e.superseded, d) {
			return // late, from a session a newer one replaced
		}
		// A new session, or the first one named after reports that named none.
		v.Doing, v.Context, v.Usage, v.Last = nil, nil, nil, nil
		if e.session != "" {
			e.superseded = append(e.superseded, e.session)
			if len(e.superseded) > SupersededKept {
				e.superseded = e.superseded[1:]
			}
		}
		e.session = d
	}
	if r.State != "" {
		if v.State == StateWorking && r.State != StateWorking {
			v.Doing = nil
		}
		v.State, v.StateAt = r.State, &at
	}
	if r.Doing != nil && v.State == StateWorking {
		v.Doing = cleanLine(*r.Doing, MaxDoingRunes)
	}
	if r.Model != nil {
		if m := cleanLine(*r.Model, MaxModelRunes); m != nil {
			v.Model = m
		}
	}
	if c := r.Context; c != nil {
		used, limit := nonNeg(c.Used), nonNeg(c.Limit)
		if used != nil || limit != nil {
			nc := ContextView{} // a copy: served views share the old one
			if v.Context != nil {
				nc = *v.Context
			}
			v.Context = &nc
			if used != nil {
				v.Context.Used = used
			}
			if limit != nil {
				v.Context.Limit = limit
			}
			v.Context.At = at
		}
	}
	if u := r.Usage; u != nil {
		in, out, cost := nonNeg(u.Input), nonNeg(u.Output), nonNeg(u.CostUSD)
		if in != nil || out != nil || cost != nil {
			nu := UsageView{Scope: UsageScopeSession}
			if v.Usage != nil {
				nu = *v.Usage
			}
			v.Usage = &nu
			if in != nil {
				v.Usage.Input = in
			}
			if out != nil {
				v.Usage.Output = out
			}
			if cost != nil {
				v.Usage.CostUSD = cost
			}
			v.Usage.At = at
		}
	}
	if r.Last != nil {
		if t := strings.TrimSpace(EscapeDisplayText(*r.Last)); t != "" {
			v.Last = &LastView{Text: strings.Clone(capRunes(t, MaxLastRunes)), At: at}
		}
	}
	v.SeenAt = at
}

// makeRoom drops the entry seen longest ago when a new one would pass
// MaxStatusEntries; b.mu is held.
func (b *AgentBoard) makeRoom() {
	for len(b.by) >= MaxStatusEntries {
		oldest, at := "", int64(0)
		for k, e := range b.by {
			if oldest == "" || e.view.SeenAt < at || (e.view.SeenAt == at && k < oldest) {
				oldest, at = k, e.view.SeenAt
			}
		}
		delete(b.by, oldest)
	}
}

// prune drops ended entries not heard from for EndedKept; b.mu is held.
func (b *AgentBoard) prune(now time.Time) {
	for k, e := range b.by {
		if e.view.State == StateEnded && now.Sub(time.UnixMilli(e.view.SeenAt)) >= EndedKept {
			delete(b.by, k)
		}
	}
}

// AgentStatuses lists the entries by label, with the stale rule applied;
// Last is left out unless previews.
func (s *Surface) AgentStatuses(previews bool) []AgentStatusView {
	now := s.m.now()
	out, labels := s.board.snapshot(now, previews)
	if len(labels) > 0 {
		ids := make([]string, len(labels))
		for i, label := range labels {
			ids[i] = s.agentID(label, s.m.ID)
		}
		// Keep showing open waits even if their harness names are unavailable.
		harnesses, _ := s.m.st.AgentHarnesses(context.Background(), ids)
		for _, label := range labels {
			out = append(out, AgentStatusView{Agent: label, Harness: harnesses[label], State: StateUnknown, SeenAt: now.UnixMilli(), Listening: true})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Agent < out[j].Agent })
	return out
}

// snapshot takes reports and waits under the same lock. Return labels
// without reports separately so their harness lookup runs outside the lock.
func (b *AgentBoard) snapshot(now time.Time, previews bool) ([]AgentStatusView, []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prune(now)
	out := make([]AgentStatusView, 0, len(b.by))
	for _, e := range b.by {
		v := e.view // shares the pointers; apply replaces them, never changes what they point to
		if v.State == StateWorking && v.StateAt != nil && now.Sub(time.UnixMilli(*v.StateAt)) >= b.stale {
			v.State = StateUnknown
		}
		v.Listening = len(b.listen[v.Agent]) > 0
		if !previews {
			v.Last = nil
		}
		out = append(out, v)
	}
	var labels []string
	for label := range b.listen {
		if b.by[label] == nil {
			labels = append(labels, label)
		}
	}
	return out, labels
}

// A plain inbox wait has the zero scope. For a2p2 wait, an empty room
// covers every room. Never retain filter values on the activity board.
type waitScope struct {
	room, kind string
}

const (
	waitFiltered   = "filtered"
	waitUnfiltered = "unfiltered"
)

// openWait counts one open inbox wait of label and returns the call that
// ends it; calling it again does nothing. It must run on every way out of
// the wait.
func (b *AgentBoard) openWait(label string, scope waitScope) (done func()) {
	b.mu.Lock()
	if b.listen[label] == nil {
		b.listen[label] = make(map[waitScope]int)
	}
	b.listen[label][scope]++
	b.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			waits := b.listen[label]
			waits[scope]--
			if waits[scope] == 0 {
				delete(waits, scope)
			}
			if len(waits) == 0 {
				delete(b.listen, label)
			}
		})
	}
}

// Listening reports whether an inbox wait is open for label.
func (b *AgentBoard) Listening(label string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.listen[label]) > 0
}

// Listening is whether an inbox wait is open for the agent label on this
// machine (D117).
func (s *Surface) Listening(label string) bool { return s.board.Listening(label) }
