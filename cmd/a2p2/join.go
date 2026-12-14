package main

// a2p2 join: an invite previewed, approved at a terminal, then the admin machine's person waited for; the words of the outcome, and the wait allow shares.

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// join previews an invite, asks the person at this terminal, accepts, and
// waits for the admin machine's person unless --no-wait. Without a
// terminal it shows the preview only.
func join(c *cmd, args []string) error {
	noWait := c.fs.Bool("no-wait", false, "do not wait for the admin machine's person")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() > 1 {
		return usagef("a2p2 join [TOKEN] [--no-wait]: one invite (starting with a2p2:), not several")
	}
	token := c.fs.Arg(0)
	if asAgent() {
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
		if terminal() {
			prompt = "Paste the full invite starting with a2p2: "
		}
		token = ask(prompt)
		if token == "" && !*c.json {
			return usagef("run a2p2 join in a terminal and paste the full invite starting with a2p2:")
		}
	}
	// A paste that lost the head still reads: when the rest parses as an
	// invite, the head is put back (D109).
	if _, err := core.DecodeToken(token); errors.Is(err, core.ErrTokenPrefix) {
		if _, err := core.DecodeToken(core.TokenPrefix + token); err == nil {
			token = core.TokenPrefix + token
		}
	}
	if _, err := core.DecodeToken(token); err != nil {
		// before anything is asked or opened for it
		return errors.New("an invite starts with a2p2: and is one line; paste all of it")
	}
	var pv localapi.PreviewResp
	cl, err := c.client()
	if err != nil {
		return err
	}
	if err := needNet(c, cl); err != nil {
		return err
	}
	if err := cl.Call(c.ctx, "room/join", localapi.JoinReq{Token: token}, &pv); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, previewText(pv))
	if pv.Member {
		fmt.Fprintln(os.Stderr, "This machine is a member already: approving fetches the room's log and changes nothing.")
	}
	if !terminal() {
		return errors.New("only a person can do this, at a terminal; ask yours to run: a2p2 join, and paste the invite " +
			"(an invite is a secret: pasted, it stays out of the shell's history)")
	}
	if !askYes("Join on these terms? Type yes: ") {
		return errors.New("not joined")
	}
	if !*noWait {
		fmt.Fprintln(os.Stderr, "Waiting for approval. Run a2p2 confirm on the admin machine; it shows a fingerprint that must be this one:")
		var st localapi.Status
		if err := cl.Call(c.ctx, "status", localapi.StatusReq{}, &st); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "  "+node.Fingerprint(st.Node))
	}
	return acceptAndWait(c, cl, localapi.AcceptReq{Token: token, Preview: pv.Preview}, *noWait, func(o localapi.AcceptResp) string {
		return joinTokenTextLabeled(o, pv.Room.Label)
	})
}

// joinTokenText is the last line of a2p2 join TOKEN.
func joinTokenText(o localapi.AcceptResp) string {
	return joinTokenTextLabeled(o, "")
}

func joinTokenTextLabeled(o localapi.AcceptResp, label string) string {
	if o.State == "signed" {
		// the admin machine's answer: escaped; isolate the remote label for RTL safety
		room := node.EscapeDisplay(o.Room)
		if label != "" {
			room = fmt.Sprintf("\"%s\" (%s)", node.Isolate(node.EscapeDisplay(label)), room)
		}
		note := ""
		if o.Note != "" {
			note = " " + node.EscapeDisplay(o.Note)
		}
		return approvalText(fmt.Sprintf("joined room %s as %s.%s", room, node.EscapeDisplay(o.Role), note), "  ")
	}
	return joinTokenOutcomeText(o)
}

// joinTokenOutcomeText is the last line of a2p2 join TOKEN, but for a
// signed join.
func joinTokenOutcomeText(o localapi.AcceptResp) string {
	if o.State == "accepted" {
		return joinPendingText
	}
	return node.EscapeDisplay(o.State) + ": " + node.EscapeDisplay(o.Reason)
}

// joinPendingText is the last line of a2p2 join TOKEN --no-wait (and of one
// whose wait ran out) while the admin's person has not decided. Running the
// join again with the same invite previews it again on the terms approved
// and waits; the room is in room list once the admin's approval is applied.
const joinPendingText = "Accepted here. Waiting for the admin's approval; the daemon keeps checking. " +
	"`a2p2 room list` shows the room once it is approved, or run this join again, without --no-wait, to wait here."

// acceptAndWait accepts the approved preview and, unless noWait, waits up
// to 30 minutes for the admin machine's person; it prints the outcome as
// text says, or the answer as received with --json.
func acceptAndWait(c *cmd, cl *localapi.Client, req localapi.AcceptReq, noWait bool, text func(localapi.AcceptResp) string) error {
	return waitJoin(c, noWait, func(waitMS int64, o *localapi.AcceptResp) ([]byte, error) {
		req.WaitMS = waitMS
		return cl.CallRaw(c.ctx, "room/join/accept", req, o)
	}, text)
}

// waitJoin asks accept, again while the join waits for the admin machine
// and unless noWait for up to 30 minutes, and prints the outcome.
func waitJoin(c *cmd, noWait bool, accept func(waitMS int64, o *localapi.AcceptResp) ([]byte, error), text func(localapi.AcceptResp) string) error {
	waitMS := int64(60000)
	if noWait {
		waitMS = 0
	}
	began := joinNow()
	deadline := began.Add(30 * time.Minute)
	said := 0 // whole minutes already said
	for {
		// Once a minute, whatever the length of a round: still waiting,
		// and that leaving is safe.
		if m := int(joinNow().Sub(began) / time.Minute); m > said && !*c.json {
			said = m
			fmt.Fprintf(os.Stderr, "still waiting for the admin machine's person (%d min); stopping here is safe: "+
				"the daemon keeps checking, and a2p2 room list shows the room once it is approved\n", m)
		}
		var o localapi.AcceptResp
		raw, err := accept(waitMS, &o)
		if err != nil {
			return err
		}
		if o.State != "accepted" || noWait || joinNow().After(deadline) {
			if *c.json {
				_, err := os.Stdout.Write(raw)
				return err
			}
			fmt.Println(text(o))
			return nil
		}
	}
}

// previewText is the invite a person accepts or not. The room's label was
// chosen by the room's creator, on another machine: it is escaped and
// isolated as every remote string a person approves (node.EscapeDisplay,
// approvalText).
func previewText(pv localapi.PreviewResp) string {
	hist := "without earlier history"
	if pv.History {
		hist = "with earlier history"
	}
	return approvalText(fmt.Sprintf("Invite to room \"%s\" (%s), as %s, %s, from admin machine %s; expires %s.",
		node.Isolate(node.EscapeDisplay(pv.Room.Label)), node.EscapeDisplay(pv.Room.ID), pv.Role, hist, short(pv.Admin), clock(pv.Expires)), "  ")
}

// joinNow is the clock of a join's wait; tests set it.
var joinNow = time.Now
