package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/wallter/a2p2/internal/display"
)

// CodeBusy is beside the codes of a Reply and the states of a Computer.
const CodeBusy = "busy"

// Refused is why another computer did not do what it was asked.
type Refused struct{ Code, Msg string }

func (r *Refused) Error() string { return r.Msg }

func (c *Computers) refused(k Known, q Request, r Reply, err error) *Refused {
	state := ""
	op, _ := Find(q.Op)
	switch {
	case errors.Is(err, ErrBusy):
		return &Refused{CodeBusy, k.Shown() + " is busy with other requests. Try again."}
	case errors.Is(err, ErrTooOld):
		state = StateTooOld
	case err != nil:
		state = StateUnreachable
	case r.Code == CodeNotAllowed && op.Needs == Write:
		return &Refused{CodeNotAllowed, k.Shown() + " lets this computer read, not write"}
	case r.Code == CodeNotAllowed:
		state = StateNotAllowed
	default:
		return &Refused{r.Code, display.EscapeDisplay(r.Error)}
	}
	return &Refused{state, c.why(k, state)}
}

// Shown is the name for a person, escaped, or the start of the id.
func (k Known) Shown() string {
	if k.Name == "" {
		return k.ID[:min(8, len(k.ID))]
	}
	return display.EscapeDisplay(k.Name)
}

// why says in words what a state other than ready means, and what to do.
func (c *Computers) why(k Known, state string) string {
	switch state {
	case StateNotAllowed:
		return k.Shown() + " does not allow this computer. If it is yours, allow it there, at a terminal: a2p2 allow remote --computer " + c.self
	case StateTooOld:
		return k.Shown() + " runs an older a2p2 without Remote Control: update a2p2 there"
	case StateUnreachable:
		return k.Shown() + " cannot be reached now: it is off, offline, or a2p2 does not run there"
	}
	return ""
}

// WriteKey makes the key of a write from one that the page or a command chose,
// so that the two never meet and the length is right.
func WriteKey(from, key string) string {
	sum := sha256.Sum256([]byte(from + " " + key))
	return hex.EncodeToString(sum[:])
}
