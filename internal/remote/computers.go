package remote

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

// What this computer knows of another one that it may be able to control.
const (
	StateReady       = "ready"
	StateNotAllowed  = "not_allowed"
	StateUnreachable = "not_reachable"
	StateTooOld      = "too_old"
	StateAsking      = "asking" // no answer yet
)

const (
	// lookWait is how long List waits for first answers.
	lookWait = 3 * time.Second
	// askTimeout bounds one question whether a computer can be controlled: one
	// that is off costs up to 3 s for each of its addresses.
	askTimeout = 6 * time.Second
	// askAtOnce bounds the questions under way at the same time.
	askAtOnce = 16
	// againAfter is the least time between two questions, also when a person
	// asks to look again.
	againAfter = 5 * time.Second
)

// keptFor is how long an answer counts while somebody looks at the list. A
// computer that says no, or is too old, changes only by an act of a person.
var keptFor = map[string]time.Duration{
	StateReady: time.Minute, StateUnreachable: time.Minute, StateNotAllowed: 10 * time.Minute, StateTooOld: 10 * time.Minute,
}

// Known is a computer that shares a room with this one.
type Known struct{ ID, Name string }

// Computer is a Known one and whether it can be controlled from here.
type Computer struct {
	Known
	State string
	Why   string // what a State other than ready means, for a person
	May   []Right
	Since time.Time // when State began, as seen from here; zero while asking
}

// Computers knows which other computers can be controlled from here, and calls
// them. It asks one only when somebody looks or uses it, and keeps what it
// learns in memory. A nil *Computers knows none.
type Computers struct {
	ctx   context.Context // of the daemon: a question outlives the look that began it
	link  Link
	known func() []Known
	// Heard says when messages last passed between this computer and another, however they did; zero if it does not
	// know. Nil knows none. Set it before the first use.
	Heard func(id string) time.Time
	// Silent says that none of the addresses of a computer answers messages, and what to do; empty if one may, or if
	// none is known. Set as Heard is.
	Silent func(id string) string
	now    func() time.Time
	slots  chan struct{}

	mu   sync.Mutex
	seen map[string]*sighting
}

type sighting struct {
	state string
	may   []Right
	since time.Time
	asked time.Time     // the last answer or failure
	last  answer        // the last answer, which a failure leaves
	busy  chan struct{} // closed when the question under way is over
}

// answer is what a computer said of itself, by its state, and when.
type answer struct {
	state string
	at    time.Time
}

// NewComputers calls others over link. A nil link reaches nobody.
func NewComputers(ctx context.Context, link Link, known func() []Known) *Computers {
	return &Computers{ctx: ctx, link: link, known: known, now: time.Now, slots: make(chan struct{}, askAtOnce), seen: map[string]*sighting{}}
}

// List gives the computers that share a room, those that can be used first. It
// asks each whose answer is too old, and waits a moment for them. With again, a
// person wants to know now: every answer older than a few seconds is too old.
func (c *Computers) List(ctx context.Context, again bool) []Computer {
	if c == nil {
		return nil
	}
	known := c.known()
	wait := time.NewTimer(lookWait)
	defer wait.Stop()
	for _, done := range c.look(known, again) {
		select {
		case <-done:
			continue
		case <-wait.C:
		case <-ctx.Done():
		}
		break
	}
	out := make([]Computer, 0, len(known))
	for _, k := range known {
		out = append(out, c.computer(k))
	}
	slices.SortStableFunc(out, func(a, b Computer) int {
		return cmp.Or(order(a.State)-order(b.State), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func order(state string) int {
	return slices.Index([]string{StateReady, StateAsking, StateUnreachable, StateTooOld, StateNotAllowed}, state)
}

// computer is what is known of k.
func (c *Computers) computer(k Known) Computer {
	c.mu.Lock()
	s := c.seen[k.ID]
	if s == nil {
		c.mu.Unlock()
		return Computer{Known: k, State: StateAsking}
	}
	out := Computer{Known: k, State: s.state, May: slices.Clone(s.may), Since: s.since}
	c.mu.Unlock()
	out.Why = c.why(k, out.State)
	return out
}

// look begins the questions that are due and gives the ends of all under way.
func (c *Computers) look(known []Known, again bool) (ends []chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range c.seen {
		if !slices.ContainsFunc(known, func(k Known) bool { return k.ID == id }) {
			delete(c.seen, id)
		}
	}
	for _, k := range known {
		s := c.seen[k.ID]
		if s == nil {
			s = &sighting{state: StateAsking}
			c.seen[k.ID] = s
		}
		kept := keptFor[s.state]
		if again {
			kept = againAfter
		}
		if s.busy == nil && (s.asked.IsZero() || c.now().Sub(s.asked) >= kept) {
			s.busy = make(chan struct{})
			go c.check(k.ID, s)
		}
		if s.busy != nil {
			ends = append(ends, s.busy)
		}
	}
	return ends
}

func (c *Computers) check(id string, s *sighting) {
	c.slots <- struct{}{}
	ctx, cancel := context.WithTimeout(c.ctx, askTimeout)
	_, _ = c.call(ctx, id, Request{Op: "status"})
	cancel()
	<-c.slots
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.state == StateAsking { // it was too busy to say
		s.state, s.since = StateUnreachable, c.now()
	}
	s.asked = c.now()
	close(s.busy)
	s.busy = nil
}

// call asks the computer id and remembers what its answer says about it.
func (c *Computers) call(ctx context.Context, id string, q Request) (Reply, error) {
	if c.link == nil {
		c.learn(id, StateUnreachable, nil)
		return Reply{}, ErrUnreachable
	}
	r, err := c.link.Call(ctx, id, q)
	op, _ := Find(q.Op)
	switch {
	case errors.Is(err, ErrBusy), errors.Is(err, ErrSlow), err != nil && ctx.Err() == context.Canceled:
	case errors.Is(err, ErrTooOld):
		c.learn(id, StateTooOld, nil)
	case err != nil:
		c.learn(id, StateUnreachable, nil)
	case r.Code == CodeNotAllowed && op.Needs == See:
		c.learn(id, StateNotAllowed, nil)
	case r.Code == CodeNotAllowed:
		c.lose(id, op.Needs)
	case q.Op == "status" && r.Code == "": // a failure there says nothing about the permission
		var st struct {
			May []Right `json:"may"`
		}
		if json.Unmarshal(r.Result, &st) == nil && slices.Contains(st.May, See) {
			c.learn(id, StateReady, st.May)
		}
	}
	return r, err
}

func (c *Computers) learn(id, state string, may []Right) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keep(id, state, may)
}

// keep is called with c.mu held.
func (c *Computers) keep(id, state string, may []Right) {
	s := c.seen[id]
	if s == nil {
		s = &sighting{}
		c.seen[id] = s
	}
	if s.state != state {
		s.since = c.now()
	}
	s.state, s.may, s.asked = state, may, c.now()
	if state != StateUnreachable {
		s.last = answer{state, s.asked}
	}
}

// lose takes one right away from what is known of a computer that can be read. Of
// any other one a refusal says nothing new.
func (c *Computers) lose(id string, right Right) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.seen[id]; s != nil && slices.Contains(s.may, See) {
		c.keep(id, StateReady, slices.DeleteFunc(slices.Clone(s.may), func(r Right) bool { return r == right }))
	}
}

// Find gives the computer that a person at a terminal names: by its name, its
// full id or the first 8 or more characters of it. What looks like an id is
// never taken for a name, since each computer chooses its own.
func (c *Computers) Find(name string) (Known, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	is := func(k Known) bool { return strings.EqualFold(k.Name, name) }
	if len(name) >= 8 && strings.Trim(name, "0123456789abcdef") == "" {
		is = func(k Known) bool { return strings.HasPrefix(k.ID, name) }
	}
	var found []Known
	if c != nil {
		found = slices.DeleteFunc(slices.Clone(c.known()), func(k Known) bool { return !is(k) })
	}
	switch len(found) {
	case 0:
		return Known{}, &Refused{Code: CodeBadRequest, Msg: "no computer of that name or id shares a room with this one: a2p2 remote lists them"}
	case 1:
		return found[0], nil
	}
	return Known{}, &Refused{Code: CodeBadRequest, Msg: "several computers have that name: give the first 8 or more characters of the id, which a2p2 remote shows"}
}

// withID gives the computer with this full id.
func (c *Computers) withID(id string) (Known, error) {
	if c != nil {
		for _, k := range c.known() {
			if k.ID == id {
				return k, nil
			}
		}
	}
	return Known{}, &Refused{Code: CodeBadRequest, Msg: "that computer shares no room with this one any more"}
}

// Ask has the computer with the full id do one operation. An error of the other
// side, or of the way to it, is a *Refused.
func (c *Computers) Ask(ctx context.Context, id string, q Request) (json.RawMessage, error) {
	k, err := c.withID(id)
	if err != nil {
		return nil, err
	}
	return c.ask(ctx, k, q)
}

func (c *Computers) ask(ctx context.Context, k Known, q Request) (json.RawMessage, error) {
	r, err := c.call(ctx, k.ID, q)
	if err == nil && r.Code == "" {
		return r.Result, nil
	}
	return nil, c.refused(k, q, r, err)
}
