package node

import (
	"context"
	"errors"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

var ErrSecretsOff = errors.New("secrets are off on this machine")

func (m *Machine) HoldSecret(room, msg, id string, allowed []string, data []byte, ttl time.Duration) error {
	if m.secrets == nil {
		return ErrSecretsOff
	}
	if err := m.secrets.Hold(secretKey{Room: room, Msg: msg, ID: id}, m.ID, allowed, data, ttl, m.now()); err != nil {
		return err
	}
	m.wakeSecrets(room)
	return nil
}

func (m *Machine) wakeSecrets(room string) {
	if m.secretWake != nil {
		m.secretWake(room)
	}
}

func (m *Machine) secretsFound(room string, cs []store.SecretCarrier) {
	if m.secretFound != nil && len(cs) > 0 {
		m.secretFound(room, cs)
	}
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

func (m *Machine) invalidateSecretIfHeld(room, msg string) {
	if m.secrets != nil {
		m.secrets.InvalidateIfHeld(room, msg, m.now())
	}
}

func (m *Machine) dropRoomSecrets(room string) {
	if m.secrets != nil {
		m.secrets.DropRoom(room, m.now())
	}
}
