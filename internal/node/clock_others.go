package node

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
)

const (
	// ClockApart is how far this machine's clock may be from the others'
	// before a person is told.
	ClockApart = time.Hour

	// clockHeardFor is how long what another machine's clock showed counts.
	clockHeardFor = time.Hour

	// maxAhead bounds the streams noted: a member could open any number.
	maxAhead = 1000
)

// otherClocks is what this run knows of the clocks of other machines: what
// they showed, and whose records are dated too far ahead to be taken.
type otherClocks struct {
	mu    sync.Mutex
	heard map[string]heardClock
	ahead map[streamAt]time.Time // the date of the first record that waits
}

type streamAt struct{ room, author, epoch string }

type heardClock struct {
	apart time.Duration // this clock less theirs
	at    time.Time     // by this clock
	run   time.Duration
}

func (c *steadyClock) ran() time.Duration {
	if c.running == nil {
		return 0
	}
	return c.running()
}

// hearClock notes what a peer's clock showed just now.
func (m *Machine) hearClock(peer string, date time.Time) {
	if date.IsZero() {
		return
	}
	now := m.now()
	m.others.mu.Lock()
	defer m.others.mu.Unlock()
	if m.others.heard == nil {
		m.others.heard = map[string]heardClock{}
	}
	m.others.heard[peer] = heardClock{apart: now.Sub(date), at: now, run: m.clock.ran()}
}

// waitsForDate notes a record that is not taken for its date.
func (m *Machine) waitsForDate(room, author, epoch string, created time.Time) {
	m.others.mu.Lock()
	defer m.others.mu.Unlock()
	if m.others.ahead == nil {
		m.others.ahead = map[streamAt]time.Time{}
	}
	k := streamAt{room, author, epoch}
	if old, ok := m.others.ahead[k]; !ok && len(m.others.ahead) < maxAhead || ok && created.Before(old) {
		m.others.ahead[k] = created
	}
}

// datesAhead is the streams whose next record is not taken yet.
func (m *Machine) datesAhead() map[streamAt]time.Time {
	limit := m.now().Add(store.FutureSlack)
	m.others.mu.Lock()
	defer m.others.mu.Unlock()
	maps.DeleteFunc(m.others.ahead, func(_ streamAt, created time.Time) bool { return !created.After(limit) })
	return maps.Clone(m.others.ahead)
}

// clocksApart is how far this clock is from those of the members heard from
// lately, as far as most of them agree: n of the all it heard from.
func (m *Machine) clocksApart(member func(string) bool) (apart time.Duration, names []string, all int) {
	now, run := m.now(), m.clock.ran()
	m.others.mu.Lock()
	defer m.others.mu.Unlock()
	var early, late []string
	least := map[bool]time.Duration{}
	for _, n := range slices.Sorted(maps.Keys(m.others.heard)) {
		h := m.others.heard[n]
		age := now.Sub(h.at)
		if age < 0 || age > clockHeardFor || m.clock.running != nil && (age-(run-h.run)).Abs() > time.Minute {
			delete(m.others.heard, n) // old, or one of the clocks was set since
			continue
		}
		if !member(n) {
			continue
		}
		all++
		if h.apart.Abs() <= ClockApart {
			continue
		}
		ahead := h.apart > 0
		if ahead {
			early = append(early, n)
		} else {
			late = append(late, n)
		}
		if d, ok := least[ahead]; !ok || h.apart.Abs() < d.Abs() {
			least[ahead] = h.apart
		}
	}
	switch {
	case 2*len(early) > all:
		return least[true], early, all
	case 2*len(late) > all:
		return least[false], late, all
	}
	return 0, nil, all
}

// OwnClockText says that this machine's clock is not that of the others, or "".
func (r *Rooms) OwnClockText() string {
	members := map[string]bool{}
	r.mu.Lock()
	for _, rl := range r.rooms {
		for _, n := range rl.st.Members {
			members[n] = true
		}
	}
	r.mu.Unlock()
	apart, names, all := r.m.clocksApart(func(n string) bool { return members[n] })
	if apart == 0 {
		return ""
	}
	who := "the clocks of " + strconv.Itoa(len(names)) + " of the " + strconv.Itoa(all) + " computers it heard from"
	if all == 1 {
		who = "the clock of " + r.machineCalled("", names[0])
	}
	if apart < 0 {
		return "the clock of this computer is " + display.Age(-apart) + " behind " + who +
			". Set it right: until then messages show wrong times here, and new ones may wait"
	}
	text := "the clock of this computer is " + display.Age(apart) + " ahead of " + who + ". Set it right"
	if apart > store.FutureSlack {
		return text + ": the others take what is sent now only in " + display.Age(apart-store.FutureSlack)
	}
	return text + ": until then messages from here show wrong times"
}

// machineCalled is a member's name with its id, of any room if none is given.
func (r *Rooms) machineCalled(room, node string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	name := ""
	for id, rl := range r.rooms {
		if room == "" || room == id {
			name = cmp.Or(name, rl.cache[node].Name)
		}
	}
	if name == "" {
		return "machine " + short(node)
	}
	return display.EscapeDisplay(name) + " (" + short(node) + ")"
}

// aheadAlerts is one alert for each member of a room whose messages wait for
// their date.
func (r *Rooms) aheadAlerts() []Alert {
	first := map[[2]string]time.Time{}
	for k, created := range r.m.datesAhead() {
		at := [2]string{k.room, k.author}
		if old, ok := first[at]; !ok || created.Before(old) {
			first[at] = created
		}
	}
	var out []Alert
	for at, created := range first {
		if held, member := r.memberOf(at[0], at[1]); !held || !member {
			continue
		}
		out = append(out, Alert{Kind: AlertClock, ID: "clock-" + at[1], Room: at[0], Node: at[1], Text: r.aheadText(at[0], at[1], created)})
	}
	slices.SortFunc(out, func(a, b Alert) int { return strings.Compare(a.Room+a.ID, b.Room+b.ID) })
	return out
}

func (r *Rooms) aheadText(room, author string, created time.Time) string {
	return "messages of " + r.machineCalled(room, author) + " are dated " + display.Age(created.Sub(r.m.now())) +
		" ahead of the clock of this computer. They are not taken before " + display.DateTime(created.Add(-store.FutureSlack)) +
		". One of the two clocks is wrong: set it right, and what is sent after that arrives at once"
}

// ClockTexts is what the clocks of this machine and of the others hold up.
func (r *Rooms) ClockTexts() []string {
	var out []string
	if own := r.OwnClockText(); own != "" {
		out = append(out, own)
	}
	for _, a := range r.aheadAlerts() {
		out = append(out, a.Text)
	}
	return out
}

// Fetching parts what an inbox waits for: how many streams are being fetched,
// and a sentence for each machine whose messages wait for their date.
func (s *Surface) Fetching(ws []Wait) (streams int, dated []string) {
	ahead := s.m.datesAhead()
	if len(ahead) == 0 {
		return Streams(ws), nil
	}
	said := map[[2]string]bool{}
	left := slices.DeleteFunc(slices.Clone(ws), func(w Wait) bool {
		_, ok := ahead[streamAt{w.Room, w.Author, w.Epoch}]
		if ok {
			said[[2]string{w.Room, w.Author}] = true
		}
		return ok
	})
	for _, a := range s.r.aheadAlerts() {
		if said[[2]string{a.Room, a.Node}] {
			dated = append(dated, a.Text)
		}
	}
	return Streams(left), dated
}
