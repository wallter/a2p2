package localapi

import (
	"errors"
	"fmt"
	"strings"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

var HeldWindowText = fmt.Sprintf(" (while among this machine's newest %d messages)", store.RegisterWindow)

func HeldForText(ids []string, maxNamed int, prefix, until, suffix string) string {
	if len(ids) == 0 {
		return ""
	}
	shown := ids
	if maxNamed > 0 && len(ids) > maxNamed {
		shown = ids[:maxNamed]
	}
	who := strings.Join(shown, ", ")
	if extra := len(ids) - len(shown); extra > 0 {
		who += fmt.Sprintf(" and %d more", extra)
	}
	if len(ids) == 1 {
		return prefix + who + " until it " + until + ", then unread for it" + HeldWindowText + suffix
	}
	return prefix + who + " until each " + until + ", then unread for each" + HeldWindowText + suffix
}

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
