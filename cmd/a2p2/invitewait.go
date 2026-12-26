// a2p2 invite at a terminal stays until the other computer asks to join, and
// asks its person there what a2p2 confirm would ask.
package main

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
)

var invitePoll = time.Second

const inviteStays = "the invite stays valid. After the other computer joins, run a2p2 confirm here"

// waitsForJoiner says whether a person is here to answer: not in a pipe, with
// --json or in an agent's shell, where invite returns at once.
func (c *cmd) waitsForJoiner() bool { return !*c.json && !c.asAgent() && c.outIsTerminal() }

func (c *cmd) awaitJoiner(cl *localapi.Client, inv localapi.InviteResp) error {
	fmt.Fprintln(c.stderr(), "\nWaiting for the other computer. Ctrl-C leaves; the invite stays valid.")
	expires, _ := time.Parse(time.RFC3339, inv.Expires)
	for {
		var qs localapi.RequestsResp
		err := cl.Call(c.ctx, "requests", localapi.Empty{}, &qs)
		// The request of this invite runs out when the invite does.
		i := slices.IndexFunc(qs.Requests, func(q localapi.Request) bool { return q.Room == inv.Room && q.Deadline == inv.Expires })
		switch {
		case c.ctx.Err() != nil:
			fmt.Fprintln(c.stderr()) // behind ^C
			return c.stopFor(inviteStays)
		case err == nil && i >= 0:
			c.dropTypedAhead()
			fmt.Fprintln(c.stderr())
			printTerms(c.stderr(), qs.Requests[i])
			return decideOrLater(c, cl, qs.Requests[i])
		case err != nil && !unreachable(err):
			return fmt.Errorf("stopped waiting: %w. %s", err, inviteStays)
		case !expires.IsZero() && time.Now().After(expires):
			return errors.New("nobody joined before the invite expired; run a2p2 invite ROOM for a new one")
		}
		sleepCtx(c.ctx, invitePoll)
	}
}

// decideOrLater asks about a request that the command itself brought up.
func decideOrLater(c *cmd, cl *localapi.Client, q localapi.Request) error {
	if err := decideShown(c, cl, q, false); err != nil {
		return fmt.Errorf("%w. To decide later: a2p2 confirm %s", err, q.ID)
	}
	return nil
}
