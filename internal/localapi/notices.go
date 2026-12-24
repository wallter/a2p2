package localapi

import (
	"errors"

	"github.com/wallter/a2p2/internal/node"
)

// HandledProblem says why the handled report that follows a reply was not sent.
// It is empty when it was, and when there was nothing to report.
func HandledProblem(err error, onDaemonFailure string) (problem string, daemonErr bool) {
	var ue *Error
	switch {
	case err == nil:
		return "", false
	case errors.As(err, &ue) && ue.User && ue.Code == node.ErrorNotAllowed && ue.Msg == node.ErrAckNotAddressed.Error():
		return "", false
	case errors.As(err, &ue) && ue.User:
		return "not sent: " + ue.Msg, false
	default:
		return onDaemonFailure, true
	}
}
