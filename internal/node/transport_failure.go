package node

import (
	"errors"
)

var ErrDialBudget = errors.New("peer: dial budget for unverified addresses spent")

func TransportFailure(err error) bool {
	if err == nil {
		return false
	}
	var pe *PullError
	switch {
	case errors.As(err, &pe),
		errors.Is(err, ErrAddrRefused),
		errors.Is(err, ErrNoRoom),
		errors.Is(err, ErrPeerNotMember),
		errors.Is(err, ErrDialBudget),
		errors.Is(err, ErrStaleGeneration),
		errors.Is(err, ErrWaitStopped):
		return false
	}
	return true
}
