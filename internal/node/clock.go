package node

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/store"
)

// What a clock hides comes back when the clock is set right. What it deletes
// does not, so nothing is deleted by a clock that jumped until the machine has
// run ClockWait with it.
const (
	ClockJump = 24 * time.Hour // more than this beside the time that passed is a jump
	ClockWait = 24 * time.Hour

	// clockKeep is how old the mark in the store may get: an idle machine
	// writes one small row this often.
	clockKeep = 3 * time.Hour
	waitKeep  = time.Hour
)

// steadyClock compares the clock with the time this process ran. While they
// disagree, mark.Ahead is the least that the clock was off since: a jump that is
// followed by a larger one waits for the first alone.
type steadyClock struct {
	now     func() time.Time
	running func() time.Duration // nil: the clock is taken as right

	mu     sync.Mutex
	mark   store.ClockMark
	at     time.Duration // running at mark.Wall
	seen   time.Duration // running at the last look, while the clock is off
	off    bool
	kept   store.ClockMark
	warned bool
}

// steady is the time to delete by: the clock, or, while a jump ahead waits, the
// time that has passed for certain.
func (c *steadyClock) steady() time.Time {
	now := c.now().Round(0) // a time with a monotonic reading would not show the jump
	if c.running == nil {
		return now
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	run := c.running()
	if c.mark.Wall.IsZero() {
		c.agree(now, run)
	}
	for {
		due := c.mark.Wall.Add(run - c.at)
		off := now.Sub(due)
		if off.Abs() <= ClockJump {
			c.agree(now, run)
			c.warned = false
			return now
		}
		if c.mark.Ahead == 0 || (off < 0) != (c.mark.Ahead < 0) {
			c.mark.Waited, c.mark.Ahead, c.off = 0, off, false
		}
		if c.off {
			c.mark.Waited += run - c.seen
		}
		c.off, c.seen = true, run
		if off < 0 {
			if c.mark.Waited >= ClockWait {
				c.agree(now, run)
			}
			return now
		}
		c.mark.Ahead = min(c.mark.Ahead, off)
		if c.mark.Waited < ClockWait {
			c.warn(off)
			return due
		}
		c.agree(due.Add(c.mark.Ahead), run)
	}
}

func (c *steadyClock) agree(wall time.Time, run time.Duration) {
	c.mark, c.at, c.off = store.ClockMark{Wall: wall}, run, false
}

func (c *steadyClock) warn(off time.Duration) {
	if c.warned {
		return
	}
	c.warned = true
	slog.Warn("the clock of this computer is "+display.Age(off)+" ahead of the time a2p2 ran. If the computer was off or asleep, all is well. "+
		"If its date is wrong, set it right: old messages are hidden by it, and deleted once a2p2 has run for "+
		display.Age(ClockWait-c.mark.Waited)+" more", "clock", c.now().Format(time.RFC3339))
}

func (c *steadyClock) load(ctx context.Context, st *store.Store) error {
	if c.running == nil {
		return nil
	}
	m, err := st.ClockMark(ctx)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mark, c.kept = m, m
	c.at = c.running()
	return nil
}

// keep writes the mark once it has moved enough, or whatever it is with now. A
// failure costs a wait after the next start.
func (c *steadyClock) keep(ctx context.Context, st *store.Store, now bool) {
	if c.running == nil {
		return
	}
	c.mu.Lock()
	m := c.mark
	if m.Wall.IsZero() {
		c.mu.Unlock()
		return
	}
	if c.off { // what has passed for certain meanwhile
		m.Wall = m.Wall.Add(c.seen - c.at)
	}
	moved := m.Wall.Sub(c.kept.Wall).Abs()
	c.mu.Unlock()
	if !now && moved < clockKeep && m.Waited-c.kept.Waited < waitKeep && (m.Waited > 0 || c.kept.Waited == 0) {
		return
	}
	if err := st.SetClockMark(ctx, m); err == nil {
		c.mu.Lock()
		c.kept = m
		c.mu.Unlock()
	}
}

// KeepClock writes at a clean stop what the clock is trusted for, so that a
// computer that starts often gets on with a wait.
func (m *Machine) KeepClock(ctx context.Context) {
	m.clock.steady()
	m.clock.keep(ctx, m.st, true)
}

// SteadyTime is the time to delete by (DESIGN 5).
func (m *Machine) SteadyTime() time.Time { return m.clock.steady() }
