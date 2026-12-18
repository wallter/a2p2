package node

import (
	"errors"
)

var ErrDialBudget = errors.New("peer: dial budget for unverified addresses spent")

type TransportError struct{ Err error }

func (e *TransportError) Error() string { return e.Err.Error() }

func (e *TransportError) Unwrap() error { return e.Err }

func AsTransport(err error) error {
	var te *TransportError
	switch {
	case err == nil,
		errors.As(err, &te),
		errors.Is(err, ErrAddrRefused),
		errors.Is(err, ErrDialBudget):
		return err
	}
	return &TransportError{Err: err}
}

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
	var te *TransportError
	return errors.As(err, &te)
}
