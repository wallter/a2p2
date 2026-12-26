// a2p2 join: preview an invite, approve it at a terminal, wait for the admin.
// With networking off, joining turns it on to connect out only.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

func join(c *cmd, args []string) error {
	noWait := c.fs.Bool("no-wait", false, "do not wait for the admin machine's person")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() > 1 {
		return usagef("a2p2 join [TOKEN] [--no-wait]: one invite (starting with a2p2:), not several")
	}
	token := c.fs.Arg(0)
	script, err := c.joinScript(token)
	if err != nil {
		return err
	}
	agent := c.asAgent() && !script
	if agent {
		cl, err := c.client()
		if err != nil {
			return err
		}
		if ok, err := allowedJoin(c, cl, token, *noWait); ok {
			return err
		}
	}
	if token == "" || token == "-" {
		prompt := ""
		if !c.asAgent() { // nor for a script
			prompt = "Paste the full invite starting with a2p2: "
		}
		if token = c.ask(prompt); token == "" {
			return usagef("no invite on standard input: paste the full invite, starting with a2p2:, or give it as the argument")
		}
	}

	if _, err := core.DecodeToken(token); errors.Is(err, core.ErrTokenPrefix) {
		if _, err := core.DecodeToken(core.TokenPrefix + token); err == nil {
			token = core.TokenPrefix + token
		}
	}
	if _, err := core.DecodeToken(token); err != nil {
		return refusal(node.ErrorInvalid, "%s", invalidInvite)
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	started, stop, err := c.dialOut(cl, !agent)
	if err != nil {
		return err
	}
	approved := false
	defer func() {
		if !approved {
			stop()
		}
	}()
	var pv localapi.PreviewResp
	if err := cl.Call(c.ctx, "room/join", localapi.JoinReq{Token: token}, &pv); err != nil {
		return err
	}
	if pv.Joined {
		return c.joinedBefore(pv)
	}
	fmt.Fprintln(c.stderr(), previewText(pv))
	if pv.Member {
		fmt.Fprintln(c.stderr(), "This computer is a member already, and that stays as it is. Joining again takes the address of the admin's computer from the invite.")
	}
	if agent {
		return refusal(node.ErrorNotAllowed, "only a person can do this, at a terminal; ask yours to run: a2p2 join, and paste the invite "+
			"(an invite is a secret: pasted, it stays out of the shell's history)")
	}
	if started {
		fmt.Fprintln(c.stderr(), "Networking was off: joining leaves it on, outbound only (this machine connects out and opens no port). To undo: a2p2 net off.")
	}
	if script {
		err = c.joinUnasked(cl, pv)
	} else if !c.askYes("Join on these terms? Type yes: ") {
		err = errors.New("not joined")
	}
	if err != nil {
		return err
	}
	approved = true
	if !*noWait && !pv.Member {
		fmt.Fprintln(c.stderr(), "Waiting for approval. Say yes where a2p2 invite waits on the admin machine, or run a2p2 confirm there. The fingerprint shown there must be this one:")
		st, err := cl.BriefStatus(c.ctx)
		if err != nil {
			return err
		}
		fmt.Fprintln(c.stderr(), "  "+node.Fingerprint(st.Node))
	}
	err = acceptAndWait(c, cl, localapi.AcceptReq{Token: token, Preview: pv.Preview}, *noWait, func(o localapi.AcceptResp) string {
		if pv.Member && o.State == wire.JoinStateSigned {
			return approvalText(fmt.Sprintf("still a member of room %s. The address of the admin's computer is up to date; to try it: a2p2 net check",
				roomText(pv.Room.Label, o.Room)), "  ")
		}
		return joinText(o, pv.Room.Label)
	})
	if err == nil && started {
		fmt.Fprintln(c.stderr(), "To accept connections too: a2p2 net on")
	}
	return err
}

// dialOut turns networking on to connect out only, if it is off and the person
// decides: reading an invite's terms needs a connection to the admin. stop
// puts it back.
func (c *cmd) dialOut(cl *localapi.Client, person bool) (started bool, stop func(), err error) {
	stop = func() {}
	var st localapi.Status
	if err := cl.Call(c.ctx, "status", localapi.StatusReq{}, &st); err != nil {
		return false, stop, err
	}
	if st.Network.State != node.NetworkOff || !person {
		return false, stop, nil
	}
	var res localapi.NetResp
	if err := cl.Call(c.ctx, "net", localapi.NetReq{State: node.NetworkOutbound}, &res); err != nil {
		return false, stop, err
	}
	stop = func() {
		// Also after Ctrl-C, and waited for: the daemon restarts to apply it.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx), netApplyWait)
		defer cancel()
		outer := c.ctx
		c.ctx = ctx
		defer func() { c.ctx = outer }()
		var off localapi.NetResp
		err := cl.Call(ctx, "net", localapi.NetReq{State: node.NetworkOff}, &off)
		if err == nil {
			_, err = netWait(c, cl, off)
		}
		if err != nil {
			fmt.Fprintln(c.stderr(), "a2p2: networking may still be on, outbound only; turn it off with a2p2 net off:", errorText(err))
		}
	}
	if _, err := netWait(c, cl, res); err != nil {
		stop()
		return false, func() {}, err
	}
	return true, stop, nil
}

const joinPendingText = "Accepted here. Waiting for the admin's approval; the daemon keeps checking. " +
	"`a2p2 room list` shows the room once it is approved, or run this join again, without --no-wait, to wait here."

// joinText is what a join that was not refused says. label is the room's, if
// the caller knows it.
func joinText(o localapi.AcceptResp, label string) string {
	if o.State != wire.JoinStateSigned {
		return joinPendingText
	}
	note := ""
	if o.Note != "" {
		note = " " + display.EscapeDisplay(o.Note)
	}
	return approvalText(fmt.Sprintf("joined room %s as %s.%s", roomText(label, o.Room), display.EscapeDisplay(o.Role), note), "  ") +
		"\nSay hello: " + hello(label, o.Room)
}

func acceptAndWait(c *cmd, cl *localapi.Client, req localapi.AcceptReq, noWait bool, text func(localapi.AcceptResp) string) error {
	return waitJoin(c, noWait, func(waitMS int64, o *localapi.AcceptResp) ([]byte, error) {
		req.WaitMS = waitMS
		return cl.CallRaw(c.ctx, "room/join/accept", req, o)
	}, text)
}

func waitJoin(c *cmd, noWait bool, accept func(waitMS int64, o *localapi.AcceptResp) ([]byte, error), text func(localapi.AcceptResp) string) error {
	waitMS := int64(60000)
	if noWait {
		waitMS = 0
	}
	began := joinNow()
	deadline := began.Add(30 * time.Minute)
	said := 0
	for {

		if m := int(joinNow().Sub(began) / time.Minute); m > said && !*c.json {
			said = m
			fmt.Fprintf(c.stderr(), "still waiting for the admin machine's person (%d min); stopping here is safe: "+
				"the daemon keeps checking, and a2p2 room list shows the room once it is approved\n", m)
		}
		var o localapi.AcceptResp
		raw, err := accept(waitMS, &o)
		if err != nil {
			if c.interrupted() {
				return c.stopFor("the daemon keeps checking for the approval, and a2p2 status shows how the join stands")
			}
			return err
		}
		switch o.State {
		case wire.JoinStateRefused, wire.JoinStateExpired, wire.JoinStateRemoved:
			return refusal(node.ErrorNotAllowed, "%s", display.EscapeDisplay(node.JoinRefusedText(o.Reason)))
		}
		if o.State == node.JoinLimited {
			if joinNow().After(deadline) {
				return refusal(node.ErrorRateLimited, "the admin's computer has put this join off for half an hour; its person can look at a2p2 doctor there")
			}
			retry := (time.Duration(o.RetryMS) * time.Millisecond).Round(time.Second)
			if noWait {
				return refusal(node.ErrorRateLimited, "the request to join was not sent yet: the admin's computer takes few joins at a time. "+
					"Run a2p2 join again in %s, with the same invite", retry)
			}
			fmt.Fprintf(c.stderr(), "The admin's computer takes few joins at a time: going on in %s.\n", retry)
			if err := joinSleep(c.ctx, retry); err != nil {
				if c.interrupted() {
					return c.stopFor("the request to join was not sent yet; run a2p2 join again, with the same invite")
				}
				return err
			}
			began, said = joinNow(), 0
			continue
		}
		if o.State != wire.JoinStateAccepted || noWait || joinNow().After(deadline) {
			return c.writeReply(raw, func(out io.Writer) { fmt.Fprintln(out, text(o)) })
		}
	}
}

func previewText(pv localapi.PreviewResp) string {
	hist := "without earlier history"
	if pv.History {
		hist = "with earlier history"
	}
	return approvalText(fmt.Sprintf("Invite to room \"%s\" (%s), as %s, %s, from admin machine %s; expires %s.",
		display.Isolate(display.EscapeDisplay(pv.Room.Label)), display.EscapeDisplay(pv.Room.ID), pv.Role, hist, short(pv.Admin), clock(pv.Expires)), "  ")
}

var joinNow = time.Now

var joinSleep = func(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// heldRoomLabel is the label of a room held here, or empty.
func heldRoomLabel(ctx context.Context, cl *localapi.Client, id string) string {
	var rs localapi.RoomsResp
	if err := cl.Call(ctx, "room/list", localapi.RoomListReq{Room: id}, &rs); err != nil || len(rs.Rooms) != 1 {
		return ""
	}
	return rs.Rooms[0].Label
}

// heldRoomName is "label" (ID) for a room held here, and the ID otherwise.
func heldRoomName(ctx context.Context, cl *localapi.Client, id string) string {
	return approvalText(roomText(heldRoomLabel(ctx, cl, id), id), "  ")
}

// roomText is "label" (ID), and the ID alone without a label; the label is
// isolated, for approvalText to set out.
func roomText(label, id string) string {
	if label == "" {
		return display.EscapeDisplay(id)
	}
	return fmt.Sprintf("\"%s\" (%s)", display.Isolate(display.EscapeDisplay(label)), display.EscapeDisplay(id))
}

// hello is the command that greets a room, by its label where one can be typed
// that is not taken for the ID of a room.
func hello(label, id string) string {
	if !core.ValidLabel(label) || core.IsRoomID(label) {
		label = display.EscapeDisplay(id)
	}
	return "a2p2 send --room " + label + " \"@everyone hello\""
}
