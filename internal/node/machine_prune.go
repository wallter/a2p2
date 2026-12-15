package node

// Register, Prune, PruneDue, Scrub and pruneIfDue: what a machine
// does to its own records over time.

import (
	"context"

	"github.com/wallter/a2p2/internal/store"
)

// Register makes agent known here. The first time, in one transaction, its
// cursors start at the current end of every stream in every room, so what
// was written to the room before it arrived is not unread for it; a
// message held then that is addressed to it is unread all the same
// (store.Register, D73). It reports whether the agent is new.
func (m *Machine) Register(ctx context.Context, agent string) (bool, error) {
	_, fresh, err := m.register(ctx, store.Agent{Label: agent})
	return fresh, err
}

func (m *Machine) register(ctx context.Context, a store.Agent) (store.Agent, bool, error) {
	if err := checkAgent(a.Label); err != nil {
		return store.Agent{}, false, err
	}
	// As Prune does, under locked: the frontier read is the one the store
	// seeds against (a head published meanwhile would be seeded for the
	// agents registered before this one, and not for it).
	var fresh bool
	run := func() error {
		var err error
		a, fresh, err = m.st.RegisterWith(ctx, m.ID, a, m.now(), a.Harness == CLIHarness, m.unadmitted)
		return err
	}
	var err error
	if m.locked != nil {
		err = m.locked(run)
	} else {
		err = run()
	}
	return a, fresh, err
}

// Prune is the pruning pass [R6]: text 30 days old by this machine's clock
// is marked expired, durably. Reads already treat such text as expired, and
// ask for this pass (PruneDue); the daemon runs it at start, hourly, and
// whenever PruneDue says so, so that text once shown as expired stays
// expired when the clock is set back.
func (m *Machine) Prune(ctx context.Context) error {
	m.pruneDue.Store(false)
	run := func() error {
		n, err := m.st.ExpireText(ctx, m.now(), m.undecided)
		if err == nil && n > 0 {
			m.wakes.touchAll()
		}
		return err
	}
	var err error
	if m.locked != nil {
		err = m.locked(run)
	} else {
		err = run()
	}
	if err != nil {
		m.pruneDue.Store(true)
		return err
	}
	return nil
}

// PruneDue reports whether a read found text past retention that only
// Prune can mark durably.
func (m *Machine) PruneDue() bool { return m.pruneDue.Load() }

// pruneIfDue runs Prune before a write or a confirmation when a read asked
// for it, so what was shown as expired is durably expired before anything
// acts on it.
// Scrub clears the secrets of invites past their expiry
// (store.SweepInviteSecrets, D78), then removes dropped text and cleared
// secrets from the store's log file (store.Scrub). The daemon runs it
// every minute.
func (m *Machine) Scrub(ctx context.Context) error {
	if _, err := m.st.SweepInviteSecrets(ctx, m.now()); err != nil {
		return err
	}
	return m.st.Scrub(ctx)
}

func (m *Machine) pruneIfDue(ctx context.Context) error {
	if m.pruneDue.Load() {
		return m.Prune(ctx)
	}
	return nil
}
