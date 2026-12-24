package node

import (
	"errors"

	"github.com/wallter/a2p2/internal/wire"
)

func TransportFailure(err error) bool {
	if err == nil {
		return false
	}
	var pe *wire.PullError
	switch {
	case errors.As(err, &pe),
		errors.Is(err, wire.ErrAddrRefused),
		errors.Is(err, ErrNoRoom),
		errors.Is(err, ErrPeerNotMember),
		errors.Is(err, wire.ErrDialBudget),
		errors.Is(err, ErrStaleGeneration),
		errors.Is(err, ErrWaitStopped):
		return false
	}
	var te *wire.TransportError
	return errors.As(err, &te)
}
