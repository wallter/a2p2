package node

import (
	"context"
	"errors"
	"time"
)

var ErrSecretsOff = errors.New("secrets are off on this machine")

func (m *Machine) HoldSecret(room, msg, id string, allowed []string, data []byte, ttl time.Duration) error {
	if m.secrets == nil {
		return ErrSecretsOff
	}
	return m.secrets.Hold(secretKey{Room: room, Msg: msg, ID: id}, m.ID, allowed, data, ttl, m.now())
}

func (m *Machine) TakeSecret(ctx context.Context, room, msg, id string) ([]byte, bool) {
	if m.secrets == nil || m.rooms == nil || !validSecretPath(room, msg, id) {
		return nil, false
	}
	vd, err := m.rooms.checkSecret(ctx, room, msg, id)
	if err != nil || vd.state != carrierLive {
		return nil, false
	}
	return m.secrets.Take(secretKey{Room: room, Msg: msg, ID: id}, m.now())
}

func (m *Machine) InvalidateSecret(room, msg string) {
	if m.secrets != nil {
		m.secrets.Invalidate(room, msg, m.now())
	}
}
