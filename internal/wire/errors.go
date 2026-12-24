package wire

import "errors"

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

// ErrAddrRefused is an address this machine does not dial on another machine's word. It reaches a person as not_allowed.
var ErrAddrRefused = errors.New("an address another machine gave is not one this machine dials")
