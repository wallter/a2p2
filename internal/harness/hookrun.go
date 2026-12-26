package harness

import (
	"context"
	"errors"
	"io"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/mailwait"
)

// HookRun is one run of a2p2 hook.
type HookRun struct {
	Harness, Event string
	Label          string // of the agent, if the hook was installed with one
	Home           string
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	// Start starts the daemon of Home after a crash, during the wait of a wake hook.
	Start func(ctx context.Context, home string) (*localapi.Client, error)
	Pace  mailwait.Pace // of that wait
}

// ErrWake ends a hook of a harness that starts a turn when the hook exits with 2.
var ErrWake = errors.New("there is mail")

// RunHook does what the hook is for: it prints the unread notice, waits for mail
// and wakes the session, or waits for a person's answer to a permission prompt.
// Nothing that goes wrong with a2p2 is an error: the session has to go on.
func RunHook(ctx context.Context, r HookRun) error {
	out, end := hookOutput(r.Harness, r.Stdout)
	defer end()
	if daemon.CheckHome(r.Home) != nil {
		return nil
	}
	cfg, err := daemon.LoadConfig(r.Home)
	if err != nil {
		cfg.Wake = daemon.WakeOff
	}
	cl := daemon.Client(r.Home)
	switch r.Event {
	case promptEvent:
		r.hookPrompt(ctx, cl)
		return nil
	case wakeEvent:
		in := r.hookInput()
		agent, session := r.hookAgent(ctx, cl, cfg.Wake, in)
		return r.hookWake(ctx, cl, agent, session, in)
	}
	ctx, cancel := context.WithTimeout(ctx, hookCallFor)
	defer cancel()
	_ = hookWith(ctx, cl, r.Harness, r.Event, r.Label, cfg.Wake, r.Stdin, out)
	return nil
}
