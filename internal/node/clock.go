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

// steadyClock compares the clock with the time this process ran.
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
		c.mark, c.at = store.ClockMark{Wall: now}, run
	}
	due := c.mark.Wall.Add(run - c.at)
	if off := now.Sub(due); off > ClockJump || off < -ClockJump {
		if c.off {
			c.mark.Waited += run - c.seen
		}
		c.off, c.seen = true, run
		switch {
		case c.mark.Waited >= ClockWait:
		case off < 0:
			return now
		default:
			c.warn(off)
			return due
		}
	}
	c.mark, c.at, c.off, c.warned = store.ClockMark{Wall: now}, run, false, false
	return now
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

// keep writes the mark once it has moved enough. A failure costs a wait after
// the next start.
func (c *steadyClock) keep(ctx context.Context, st *store.Store) {
	if c.running == nil {
		return
	}
	c.mu.Lock()
	m := c.mark
	moved := m.Wall.Sub(c.kept.Wall)
	c.mu.Unlock()
	if moved < 0 {
		moved = -moved
	}
	if moved < clockKeep && m.Waited-c.kept.Waited < waitKeep && (m.Waited > 0 || c.kept.Waited == 0) {
		return
	}
	if err := st.SetClockMark(ctx, m); err == nil {
		c.mu.Lock()
		c.kept = m
		c.mu.Unlock()
	}
}

// SteadyTime is the time to delete by (DESIGN 5).
func (m *Machine) SteadyTime() time.Time { return m.clock.steady() }
