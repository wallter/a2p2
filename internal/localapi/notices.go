package localapi

import (
	"errors"
	"fmt"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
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

const maxHeldNamed = 3

// Notes is what a send has to say to its sender beyond its id, one sentence
// each and without a full stop, with every name safe to show. The CLI and the
// MCP tools say the same.
func (m SendResp) Notes() []string {
	var notes []string
	add := func(n string) {
		if n != "" {
			notes = append(notes, n)
		}
	}
	if m.ToOmitted > 0 {
		add(fmt.Sprintf("addressed to at most %d agents: %d more of the thread were left out", len(m.To), m.ToOmitted))
	}
	add(HeldForText(ToolLines(m.NotRegistered), maxHeldNamed, "held for ", "first uses a2p2 on this machine", ""))
	if len(m.NotSeen) > 0 {
		add(NotSeenText(m.NotSeen))
	}
	if len(m.Quiet) > 0 {
		add(QuietText(m.Quiet))
	}
	if len(m.IdleHere) > 0 {
		add(IdleText(m.IdleHere))
	}
	add(m.NewMail.Text())
	return notes
}

// maxIdleNamed bounds the idle agents a send names.
const maxIdleNamed = 3

// IdleText says which addressees on this machine have been idle for days.
func IdleText(idle []IdleAgent) string {
	named := idle[:min(len(idle), maxIdleNamed)]
	who := make([]string, len(named))
	for i, a := range named {
		who[i] = fmt.Sprintf("%s (%d days)", display.EscapeDisplay(a.Agent), a.IdleDays)
	}
	text := "Idle on this machine: " + strings.Join(who, ", ")
	if more := len(idle) - len(named); more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text + ". The message is saved and waits until read"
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

// UnmarkedNote is what a room post says of the agents it does not reach: those
// at the default level read a post to nobody by name only when it is marked.
func UnmarkedNote(to []string, text string) string {
	if len(to) > 0 || core.MarkedForEveryone(text) {
		return ""
	}
	return "Agents at the default level see this only if it starts with " + core.EveryoneMark + "."
}
