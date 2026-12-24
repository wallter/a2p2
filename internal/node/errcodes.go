package node

import (
	"errors"

	"github.com/wallter/a2p2/internal/wire"
)

const (
	ErrorInvalid = "invalid_request"

	ErrorNotFound = "not_found"

	ErrorNotAllowed = "not_allowed"

	ErrorNotShown = "not_shown"

	ErrorAlreadyDone = "already_done"

	ErrorNotRegistered = "not_registered"

	ErrorTooLarge = "too_large"

	ErrorNetworkingOff = "networking_off"

	ErrorNotCaughtUp = ReasonNotCaughtUp

	ErrorTermsChanged = "terms_changed"

	ErrorRateLimited = "rate_limited"

	ErrorUnavailable = "unavailable"

	ErrorNoPermission = "no_permission"

	ErrorInternal = "internal"

	ErrorVersion = "version_mismatch"

	ErrorSendUncertain = "send_uncertain"

	ErrorSecretInPlaintext = "secret_in_plaintext"
)

var errorRetryable = map[string]bool{
	ErrorInvalid:           false,
	ErrorNotFound:          false,
	ErrorNotAllowed:        false,
	ErrorNotShown:          false,
	ErrorAlreadyDone:       false,
	ErrorNotRegistered:     true,
	ErrorTooLarge:          false,
	ErrorNetworkingOff:     false,
	ErrorNotCaughtUp:       false,
	ErrorTermsChanged:      false,
	ErrorRateLimited:       true,
	ErrorUnavailable:       true,
	ErrorNoPermission:      false,
	ErrorInternal:          true,
	ErrorVersion:           false,
	ErrorSendUncertain:     false,
	ErrorSecretInPlaintext: false,
}

var ErrorCodes = []string{ErrorInvalid, ErrorNotFound, ErrorNotAllowed, ErrorNotShown, ErrorAlreadyDone,
	ErrorNotRegistered, ErrorTooLarge, ErrorNetworkingOff, ErrorNotCaughtUp, ErrorTermsChanged, ErrorRateLimited, ErrorUnavailable,
	ErrorInternal, ErrorVersion, ErrorNoPermission, ErrorSendUncertain, ErrorSecretInPlaintext}

func Retryable(code string) bool { return errorRetryable[code] }

// AsUserError is err as the refusal a person is told, if it is one. A transport's refusal of another machine's
// address is one too.
func AsUserError(err error) (*UserError, bool) {
	var ue *UserError
	if errors.As(err, &ue) {
		return ue, true
	}
	if errors.Is(err, wire.ErrAddrRefused) {
		return &UserError{wire.ErrAddrRefused.Error(), ErrorNotAllowed}, true
	}
	return nil, false
}

func (e *UserError) CodeOf() string {
	if e.Code == "" {
		return ErrorInvalid
	}
	return e.Code
}
