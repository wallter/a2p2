package wire

import (
	"context"
	"errors"
	"time"
)

const SecretMaxBytes = 64 << 10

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
