package node

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

type existing struct{ r *rec }

func (existing) Error() string { return "already reported" }

func (m *Machine) Handled(ctx context.Context, room, agent, ref, version string) (Sent, error) {
	s, _, err := m.handled(ctx, room, agent, ref, version)
	return s, err
}

func (m *Machine) handled(ctx context.Context, room, agent, ref, version string) (Sent, string, error) {
	var handledVersion string
	s, err := m.write(ctx, room, agent, func(v *roomView, f *core.RecordFields) error {
		f.Kind, f.Ref = core.KindHandled, ref
		t, err := v.get(ref)
		if err != nil {
			return err
		}
		if t == nil {
			return ErrNotHeld
		}
		if !store.CanHandle(t.f, t.author, m.ID, agent) {
			switch {
			case t.f.Kind != core.KindMessage:
				return ErrAckNotMessage
			case t.author == m.ID && t.f.Agent == agent:
				return ErrAckOwn
			}
			return ErrAckNotAddressed
		}
		hs, err := v.refs(ref)
		if err != nil {
			return err
		}
		for _, h := range hs {
			if h.f.Kind == core.KindHandled && h.author == m.ID && h.f.Agent == agent && h.effect == store.EffectOK {
				return existing{h}
			}
		}

		saw, err := sawText(v, agent, t)
		if err != nil {
			return err
		}
		if !saw {
			return ErrAckNotShown
		}
		if handledVersion, err = shownCurrent(v, agent, t, version, ErrAckTextChanged, ErrAckTextPending); err != nil {
			return err
		}
		cut, err := v.cutTexts(agent)
		if err == nil && cut.lacks(t.id, handledVersion, false) {
			err = ErrAckCut
		}
		return err
	})
	var ex existing
	if errors.As(err, &ex) {
		return Sent{ID: ex.r.id, Room: room, Created: ex.r.f.Created, Already: true}, "", nil
	}
	if err != nil {
		return s, "", err
	}
	return s, handledVersion, nil
}

func (m *Machine) write(ctx context.Context, room, agent string, decide func(*roomView, *core.RecordFields) error) (Sent, error) {
	return m.writeWith(ctx, room, agent, decide, nil)
}

func (m *Machine) writeWith(ctx context.Context, room, agent string, decide func(*roomView, *core.RecordFields) error,
	put func(context.Context, time.Time, func(*store.Reader) (*core.VerifiedRecord, error)) (*core.VerifiedRecord, error)) (Sent, error) {
	if put == nil {
		put = m.st.Write
	}
	if err := checkAgent(agent); err != nil {
		return Sent{}, err
	}
	if err := m.pruneIfDue(ctx); err != nil {
		return Sent{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	var epoch string
	r, err := put(ctx, now, func(rd *store.Reader) (rec *core.VerifiedRecord, err error) {
		rec, epoch, err = m.buildRecord(rd, room, agent, now, decide, m.newEpoch)
		return rec, err
	})
	if err != nil {
		return Sent{}, err
	}
	m.out[room] = epoch
	f := r.Fields()
	if f.Files == "" {
		m.wakes.touchWrite(room, m.ID, f)
	} else {
		m.wakes.touch(room)
	}
	if k := f.Kind; k == core.KindReplace || k == core.KindWithdraw {
		if m.filesChanged != nil {
			m.filesChanged(ctx, room)
		}
		m.invalidateSecretIfHeld(room, f.Ref)
	}
	return Sent{ID: r.ID(), Room: room, Created: f.Created}, nil
}

func (m *Machine) buildRecord(rd *store.Reader, room, agent string, now time.Time, decide func(*roomView, *core.RecordFields) error,
	epochFn func() string) (*core.VerifiedRecord, string, error) {
	if m.setAside != nil {
		if err := m.setAside(room); err != nil {
			return nil, "", err
		}
	}
	v := m.newView(rd, room, now)
	if err := v.load(); err != nil {
		return nil, "", err
	}
	if err := v.requireAgent(agent); err != nil {
		return nil, "", err
	}
	f := core.RecordFields{Room: room, Agent: agent}
	if err := decide(v, &f); err != nil {
		return nil, "", err
	}
	epoch := m.out[room]
	var contig int64
	for _, s := range v.streams {
		if s.Author == m.ID && s.Epoch == epoch {
			contig = s.Contig
		}
	}
	if epoch == "" || contig == 0 {
		links, err := v.ownHeads(m.ID)
		if err != nil {
			return nil, "", err
		}
		epoch, f.Seq, f.Links = epochFn(), 1, links
	} else {
		last, err := v.at(streamKey{m.ID, epoch}, contig, 1)
		if err != nil || last == nil {
			return nil, "", errors.Join(err, errors.New("own stream lost its last record"))
		}
		f.Seq, f.Prev = contig+1, last.id
	}
	f.Epoch, f.Created = epoch, now
	rec, err := core.NewRecord(m.key, f)
	if err != nil {
		return nil, "", writeErr(err)
	}
	vr, err := rec.Verified(m.ownKeys())
	return vr, epoch, err
}

func (m *Machine) checkWrite(ctx context.Context, room, agent string, decide func(*roomView, *core.RecordFields) error) error {
	if err := checkAgent(agent); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	return m.st.View(ctx, func(rd *store.Reader) error {
		_, _, err := m.buildRecord(rd, room, agent, now, decide, func() string { return "0000000000000001" })
		return err
	})
}

func (m *Machine) newEpoch() string {
	var b [8]byte
	for b == [8]byte{} {
		m.rand(b[:])
	}
	return hex.EncodeToString(b[:])
}

func checkAgent(agent string) error {
	if !core.ValidLabel(agent) {
		return userErr("bad agent label")
	}
	return nil
}
