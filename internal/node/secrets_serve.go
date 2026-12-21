package node

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/store"
)

var (
	ErrSecretNotHeld   = errors.New("secret: the other machine does not hold it, or may not serve it")
	ErrSecretNotMember = errors.New("secret: not a member of the room")
)

type SecretRetryError struct{ After time.Duration }

func (e *SecretRetryError) Error() string { return "secret: the other machine is busy; try again" }

type SecretTransport interface {
	GetSecret(ctx context.Context, peer, room, msg, id string) ([]byte, time.Duration, error)
	PutSecret(ctx context.Context, peer, room, msg, id string, data []byte, remaining time.Duration) error
}

type SecretServer struct {
	m *Machine
	r *Rooms
}

func NewSecretServer(r *Rooms) *SecretServer { return &SecretServer{m: r.m, r: r} }

func (s *SecretServer) ServeSecretGet(ctx context.Context, from, room, msg, id string) ([]byte, time.Duration, error) {
	if s.m.secrets == nil || !validSecretPath(room, msg, id) {
		return nil, 0, ErrNotHeldFile
	}
	vd, err := s.r.checkSecret(ctx, room, msg, id)
	if err != nil {
		return nil, 0, unavailable(err)
	}
	if !vd.known || !slices.Contains(vd.members, from) {
		return nil, 0, notMember()
	}
	if vd.state != carrierLive || vd.author != s.m.ID {
		return nil, 0, ErrNotHeldFile
	}
	data, remaining, ok := s.m.secrets.Serve(secretKey{Room: room, Msg: msg, ID: id}, from, s.m.now())
	if !ok {
		return nil, 0, ErrNotHeldFile
	}
	return data, remaining, nil
}

func (s *SecretServer) ServeSecretPut(ctx context.Context, from, room, msg, id string, data []byte, remaining time.Duration) error {
	if s.m.secrets == nil || !validSecretPath(room, msg, id) || from == s.m.ID {
		return ErrNotHeldFile
	}
	vd, err := s.r.checkSecret(ctx, room, msg, id)
	if err != nil {
		return unavailable(err)
	}
	if vd.state != carrierLive || vd.author != from || !slices.Contains(vd.members, from) {
		return ErrNotHeldFile
	}
	_ = s.m.hookAt("secrets:put_admit")
	s.r.mu.Lock()
	if s.r.rooms[room] == nil {
		s.r.mu.Unlock()
		return ErrNotHeldFile
	}
	err = s.m.secrets.Admit(secretKey{Room: room, Msg: msg, ID: id}, from, data, remaining, s.m.now())
	s.r.mu.Unlock()
	if err != nil {
		return ErrNotHeldFile
	}
	return nil
}

func validSecretPath(room, msg, id string) bool {
	return core.ValidRoom(room) && validRecordID(msg) && core.ValidSecretID(id)
}

type carrierState uint8

const (
	carrierAbsent carrierState = iota
	carrierDead
	carrierLive
)

type secretVerdict struct {
	known   bool
	state   carrierState
	author  string
	members []string
}

func (r *Rooms) checkSecret(ctx context.Context, room, msg, id string) (secretVerdict, error) {
	var vd secretVerdict
	err := r.within(ctx, room, r.m.now(), func(v *roomView, st members.State, _ int64) (err error) {
		vd = secretVerdict{known: true, members: slices.Clone(st.Members)}
		vd.state, vd.author, err = carrierOf(v, st, msg, id)
		return err
	})
	if errors.Is(err, ErrNoRoom) {
		return secretVerdict{}, nil
	}
	if err != nil {
		return secretVerdict{}, err
	}
	if vd.state == carrierDead && r.m.secrets != nil && r.m.secrets.Holds(room, msg) {
		r.m.secrets.Invalidate(room, msg, r.m.now())
	}
	return vd, nil
}

func carrierOf(v *roomView, st members.State, msg, id string) (carrierState, string, error) {
	h, ok, err := v.rd.Record(v.room, msg)
	if err != nil || !ok {
		return carrierAbsent, "", err
	}
	f := h.Record.Fields()
	if f.Kind != core.KindMessage || f.Secret != id {
		return carrierAbsent, "", nil
	}
	author := h.Record.Author()
	if h.Reason != store.ReasonLive || !slices.Contains(st.Members, v.self) ||
		author != v.self && !slices.Contains(st.Members, author) {
		return carrierDead, author, nil
	}
	mf, err := v.rd.MessageFiles(v.room, msg, v.self, v.now)
	if err != nil {
		return carrierAbsent, "", err
	}
	if mf.Gone || mf.Winner == nil || mf.Winner.ID != msg || !mf.Winner.Keep {
		return carrierDead, author, nil
	}
	return carrierLive, author, nil
}
