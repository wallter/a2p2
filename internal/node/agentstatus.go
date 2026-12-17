package node

import (
	"context"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

const (
	DefaultStatusStale = 10 * time.Minute

	EndedKept = 24 * time.Hour

	MaxDoingRunes = 120
	MaxLastRunes  = 2000
	MaxModelRunes = 120

	MaxStatusEntries = 256

	SupersededKept = 8

	UsageScopeSession = "session"
)

const (
	StateWorking = "working"
	StateIdle    = "idle"
	StateWaiting = "waiting"
	StateEnded   = "ended"
	StateUnknown = "unknown"
)

type StatusReport struct {
	Agent   string
	Session string
	State   string
	Doing   *string
	Model   *string
	Context *ContextReport
	Usage   *UsageReport
	Last    *string
}

type ContextReport struct{ Used, Limit *int64 }

type UsageReport struct {
	Input, Output *int64
	CostUSD       *float64
}

type AgentStatusView struct {
	Agent   string       `json:"agent"`
	Harness string       `json:"harness"`
	State   string       `json:"state"`
	StateAt *int64       `json:"state_at"`
	Doing   *string      `json:"doing"`
	Model   *string      `json:"model"`
	Context *ContextView `json:"context"`
	Usage   *UsageView   `json:"usage"`
	Last    *LastView    `json:"last,omitempty"`
	SeenAt  int64        `json:"seen_at"`

	Listening bool `json:"listening"`
}

type ContextView struct {
	Used  *int64 `json:"used"`
	Limit *int64 `json:"limit"`
	At    int64  `json:"at"`
}

type UsageView struct {
	Scope   string   `json:"scope"`
	Input   *int64   `json:"input"`
	Output  *int64   `json:"output"`
	CostUSD *float64 `json:"cost_usd"`
	At      int64    `json:"at"`
}

type LastView struct {
	Text string `json:"text"`
	At   int64  `json:"at"`
}

type agentStatusEntry struct {
	view       AgentStatusView
	session    string
	superseded []string
}

func sessionDigest(id string) string {
	if id == "" {
		return ""
	}
	return core.HashHex([]byte(id))[:32]
}

type AgentBoard struct {
	mu    sync.Mutex
	stale time.Duration
	by    map[string]*agentStatusEntry

	listen map[string]map[waitScope]int
}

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
	s = strings.Clone(capRunes(s, n))
	return &s
}

func nonNeg[T int64 | float64](p *T) *T {
	if p == nil || *p < 0 {
		return nil
	}
	v := *p
	return &v
}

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
			return
		}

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
			nc := ContextView{}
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

func (b *AgentBoard) prune(now time.Time) {
	for k, e := range b.by {
		if e.view.State == StateEnded && now.Sub(time.UnixMilli(e.view.SeenAt)) >= EndedKept {
			delete(b.by, k)
		}
	}
}

func (s *Surface) AgentStatuses(previews bool) []AgentStatusView {
	now := s.m.now()
	out, labels := s.board.snapshot(now, previews)
	if len(labels) > 0 {
		ids := make([]string, len(labels))
		for i, label := range labels {
			ids[i] = s.agentID(label, s.m.ID)
		}

		harnesses, _ := s.m.st.AgentHarnesses(context.Background(), ids)
		for _, label := range labels {
			out = append(out, AgentStatusView{Agent: label, Harness: harnesses[label], State: StateUnknown, SeenAt: now.UnixMilli(), Listening: true})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Agent < out[j].Agent })
	return out
}

func (b *AgentBoard) snapshot(now time.Time, previews bool) ([]AgentStatusView, []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prune(now)
	out := make([]AgentStatusView, 0, len(b.by))
	for _, e := range b.by {
		v := e.view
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

type waitScope struct {
	room, kind string
}

const (
	waitFiltered   = "filtered"
	waitUnfiltered = "unfiltered"
)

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

func (b *AgentBoard) Listening(label string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.listen[label]) > 0
}

func (s *Surface) Listening(label string) bool { return s.board.Listening(label) }
