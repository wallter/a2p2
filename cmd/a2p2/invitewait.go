// a2p2 invite at a terminal stays until the other computer asks to join, and
// asks its person there what a2p2 confirm would ask.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/store"
)

var invitePoll = time.Second

const (
	// awayLooks is how many looks in a row fail before the wait says that the
	// daemon is away: one that restarts is back sooner.
	awayLooks = 3
	// inviteLookWait bounds one look: a daemon that hangs answers none.
	inviteLookWait = 5 * time.Second
)

const inviteStays = "the invite stays valid. After the other computer joins, run a2p2 confirm here"

// waitsForJoiner says whether a person is here to answer: not in a pipe, with
// --json or in an agent's shell, where invite returns at once.
func (c *cmd) waitsForJoiner() bool { return !*c.json && !c.asAgent() && c.outIsTerminal() }

func (c *cmd) awaitJoiner(cl *localapi.Client, inv localapi.InviteResp) error {
	fmt.Fprintln(c.stderr(), "\nWaiting for the other computer. Ctrl-C leaves; the invite stays valid.")
	expires, timeErr := time.Parse(time.RFC3339, inv.Expires)
	away := 0
	for {
		q, over, err := c.joinerAsks(cl, inv.Token)
		switch {
		case c.ctx.Err() != nil:
			fmt.Fprintln(c.stderr()) // behind ^C
			return c.stopFor(inviteStays)
		case over:
			return err
		case err != nil && !unreachable(err):
			return fmt.Errorf("stopped waiting: %w. %s", err, inviteStays)
		case err == nil && q != nil:
			c.dropTypedAhead()
			fmt.Fprintln(c.stderr())
			printTerms(c.stderr(), *q)
			return decideOrLater(c, cl, *q)
		case err == nil:
			away = 0
		case timeErr == nil && time.Now().After(expires):
			return errors.New("the a2p2 daemon on this computer does not answer, and the invite has expired; run a2p2 invite ROOM for a new one")
		default:
			if away++; away == awayLooks {
				fmt.Fprintln(c.stderr(), "The a2p2 daemon on this computer does not answer, so nobody can join now. a2p2 status in another terminal starts it if it is not running.")
			}
		}
		sleepCtx(c.ctx, invitePoll)
	}
}

// joinerAsks gives the request that the invite led to, once there is one to
// decide. over says that nothing is left to wait for, with an error unless the
// other computer is in.
func (c *cmd) joinerAsks(cl *localapi.Client, token string) (q *localapi.Request, over bool, err error) {
	ctx, cancel := context.WithTimeout(c.ctx, inviteLookWait)
	defer cancel()
	var f localapi.InviteFate
	if err := cl.Call(ctx, "room/invite/state", localapi.JoinReq{Token: token}, &f); err != nil {
		return nil, false, err
	}
	switch f.State {
	case "":
		return nil, false, nil
	case store.RequestPending:
		var qs localapi.RequestsResp
		if err := cl.Call(ctx, "requests", localapi.Empty{}, &qs); err != nil {
			return nil, false, err
		}
		if i := slices.IndexFunc(qs.Requests, func(q localapi.Request) bool { return q.ID == f.Request }); i >= 0 {
			return &qs.Requests[i], false, nil
		}
		return nil, false, nil // decided in this moment: the next look says how
	case store.RequestApproved: // on the page, or a member that joined again
		fmt.Fprintln(c.stderr(), "The other computer is in the room. Nothing is left to confirm here.")
		return nil, true, nil
	case store.RequestDeclined:
		return nil, true, errors.New("the other computer's request was declined")
	case store.InviteExpired:
		return nil, true, errors.New("nobody joined before the invite expired; run a2p2 invite ROOM for a new one")
	}
	return nil, true, fmt.Errorf("the invite no longer works (%s); run a2p2 invite ROOM for a new one", display.EscapeDisplay(cmp.Or(f.Reason, f.State)))
}

// decideOrLater asks about a request that the command itself brought up.
func decideOrLater(c *cmd, cl *localapi.Client, q localapi.Request) error {
	if err := decideShown(c, cl, q, false); err != nil {
		if c.halted != nil {
			c.halted = c.stopFor("to decide later: a2p2 confirm " + q.ID)
		}
		return fmt.Errorf("%w. To decide later: a2p2 confirm %s", err, q.ID)
	}
	return nil
}
