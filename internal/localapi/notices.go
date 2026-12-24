package localapi

import (
	"errors"

	"github.com/wallter/a2p2/internal/node"
)

// ReplyAckReport words the outcome of the handled report that follows a reply.
// It is empty when there was nothing to report.
func ReplyAckReport(already bool, err error, onDaemonFailure string) (report string, daemonErr bool) {
	var ue *Error
	switch {
	case err == nil && already:
		return "sent before: the original was already marked handled", false
	case err == nil:
		return "sent: the original is marked handled", false
	case errors.As(err, &ue) && ue.User && ue.Code == node.ErrorNotAllowed && ue.Msg == node.ErrAckNotAddressed.Error():
		return "", false
	case errors.As(err, &ue) && ue.User:
		return "not sent: " + ue.Msg, false
	default:
		return onDaemonFailure, true
	}
}
