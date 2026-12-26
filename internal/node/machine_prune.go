package node

import (
	"context"

	"github.com/wallter/a2p2/internal/store"
)

func (m *Machine) Register(ctx context.Context, agent string) (bool, error) {
	_, fresh, err := m.register(ctx, store.Agent{Label: agent}, store.LevelAll)
	return fresh, err
}

func (m *Machine) register(ctx context.Context, a store.Agent, defaultLevel string) (store.Agent, bool, error) {
	if err := checkAgent(a.Label); err != nil {
		return store.Agent{}, false, err
	}

	var fresh bool
	run := func() error {
		var err error
		a, fresh, err = m.st.RegisterWith(ctx, m.ID, a, m.now(), a.Harness == CLIHarness, defaultLevel, m.unadmitted)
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

func (m *Machine) Prune(ctx context.Context) error {
	m.pruneDue.Store(false)
	run := func() error {
		n, err := m.st.ExpireText(ctx, m.clock.steady(), m.undecided)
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
	m.clock.keep(ctx, m.st, false)
	return nil
}

func (m *Machine) PruneDue() bool { return m.pruneDue.Load() }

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
