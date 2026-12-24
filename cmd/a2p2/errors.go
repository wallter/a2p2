// How a command fails: the one shape of an error with --json and the words the
// command line puts on a daemon's refusal. Exit codes are in exitCode: 1 for a
// refusal or a failure, 2 for wrong usage.
package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/members"
	"github.com/wallter/a2p2/internal/node"
)

var errUsage = errors.New("usage")

func errorText(err error) string { return display.EscapeDisplay(err.Error()) }

func usagef(format string, a ...any) error {
	return fmt.Errorf("%w: %s", errUsage, fmt.Sprintf(format, a...))
}

// refusal is a refusal the command line itself makes, with a code of the local
// API.
func refusal(code, format string, a ...any) error {
	return &localapi.Error{User: true, Code: code, Msg: fmt.Sprintf(format, a...)}
}

func errorCode(err error) string {
	var le *localapi.Error
	switch {
	case errors.As(err, &le) && le.Code != "":
		return le.Code
	case errors.As(err, &le) || errors.Is(err, errUsage):
		return node.ErrorInvalid
	case errors.Is(err, errNoTerminal):
		return node.ErrorNotAllowed
	case unreachable(err):
		return node.ErrorUnavailable
	}
	return node.ErrorInternal
}

// reported is an error already written to stdout as JSON.
type reported struct{ error }

func (r reported) Unwrap() error { return r.error }

// childExit is an exit status with a meaning of its own, and nothing to say.
type childExit int

func (e childExit) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

// reportJSON writes {"error","code"} for a command that failed under --json
// before it printed anything of its own.
func reportJSON(w io.Writer, err error) error {
	var child childExit
	if errors.Is(err, errWaitRanOut) || errors.As(err, &child) {
		return err
	}
	out := struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}{strings.TrimPrefix(err.Error(), errUsage.Error()+": "), errorCode(err)}
	if writeJSON(w, out) != nil {
		return err
	}
	return reported{err}
}

// printed notes whether a command has written to stdout.
type printed struct {
	w   io.Writer
	any bool
}

func (p *printed) Write(b []byte) (int, error) {
	p.any = p.any || len(b) > 0
	return p.w.Write(b)
}

const badAgentIDSuffix = " is not an agent id (label@machine, as peers and a2p2 status list them; or human, or everyone)"

const invalidInvite = "that invite is not valid: it may be cut short or mistyped. " +
	"Paste the whole invite, starting with a2p2:, or ask for a new one"

// cliError puts the command line's next step on a daemon's refusal.
func cliError(err *localapi.Error) error {
	say := func(msg string) error { e := *err; e.Msg = msg; return &e }
	switch {
	case strings.HasPrefix(err.Msg, "no room ") && strings.HasSuffix(err.Msg, " here"):
		return fmt.Errorf("%w. Run a2p2 room list to see rooms on this machine", err)
	case strings.HasSuffix(err.Msg, badAgentIDSuffix):
		id := strings.TrimSuffix(err.Msg, badAgentIDSuffix)
		return say(id + " needs a full agent ID, such as human@1a2b3c4d. Run a2p2 room list ROOM for machine IDs")
	case strings.HasPrefix(err.Msg, "not an invite:"), strings.HasPrefix(err.Msg, "bad invite token:"):
		return say(invalidInvite)
	case strings.HasPrefix(err.Msg, "no member ") && strings.HasSuffix(err.Msg, " in the room"):
		return fmt.Errorf("%w. Run a2p2 room list ROOM to see its machines", err)
	case err.Msg == "no such request":
		return say("no request with that ID is waiting. Run a2p2 confirm to list them")
	case err.Msg == members.ReasonAlreadyAdmin:
		return say("this machine already lists that member as an admin. Run a2p2 room list ROOM to see the members")
	case err.Msg == node.ErrNotHeld.Error():
		return say("this machine has no message with that ID. Run a2p2 history --room ROOM to find a message ID")
	}
	return err
}
