package main

// a2p2 confirm: the pending requests, or one decided at a terminal; decide sends the decision, repeating an approval the daemon refused for want of a caught-up log.

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// confirm lists requests, or decides one. Deciding is asked at a terminal
// and recorded; no agent tool reaches it.
func confirm(c *cmd, args []string) error {
	decline := c.fs.Bool("decline", false, "decline instead of approving")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() > 1 {
		return usagef("a2p2 confirm [ID] [--decline]: one request id at a time; a2p2 confirm alone lists the pending ones")
	}
	var qs localapi.RequestsResp
	id := c.fs.Arg(0)
	if id == "" && terminal() && !*c.json {
		// One request waits and a person is here: ask about it right away.
		if err := c.call("requests", localapi.Empty{}, &qs, nil); err != nil {
			return err
		}
		if len(qs.Requests) == 1 {
			id = qs.Requests[0].ID
		}
	}
	if id == "" {
		return c.call("requests", localapi.Empty{}, &qs, func(out io.Writer) {
			if len(qs.Requests) == 0 {
				fmt.Fprintln(out, "No pending requests.")
			}
			for _, q := range qs.Requests {
				printTerms(out, q)
				fmt.Fprintln(out)
			}
			if len(qs.Requests) > 0 {
				fmt.Fprintln(out, "Run a2p2 confirm ID to approve, or a2p2 confirm ID --decline to decline.")
			}
		})
	}
	if !terminal() {
		words := []string{"a2p2", "confirm", id}
		if *decline {
			words = append(words, "--decline")
		}
		return personNeeded(words...)
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	if err := cl.Call(c.ctx, "requests", localapi.Empty{}, &qs); err != nil {
		return err
	}
	var q *localapi.Request
	for i := range qs.Requests {
		if qs.Requests[i].ID == id {
			q = &qs.Requests[i]
		}
	}
	if q == nil {
		return errors.New("no request " + id + " is waiting; run a2p2 confirm to list them")
	}
	verb := "Approve"
	if *decline {
		verb = "Decline"
	}
	printTerms(os.Stderr, *q)
	if !askYes(verb + " request " + id + "? Type yes: ") {
		return errors.New("nothing decided")
	}
	send := func(q localapi.ConfirmReq) (localapi.ConfirmResp, []byte, error) {
		var r localapi.ConfirmResp
		raw, err := cl.CallRaw(c.ctx, "confirm", q, &r)
		return r, raw, err
	}
	// the text and terms digest shown go with the decision; the daemon
	// refuses a decision on a request whose text changed since, and an
	// approval whose terms are not the request's current ones
	r, raw, err := decide(send, askYes, os.Stderr, localapi.ConfirmReq{ID: id, Approve: !*decline, Terms: q.Terms, Text: q.Text})
	var ue *localapi.Error
	if errors.As(err, &ue) && ue.Msg == node.RequestChangedText {
		return errors.New("request " + id + " changed since it was shown; nothing was decided. Run a2p2 confirm " + id + " again to see it as it is now")
	}
	if err != nil {
		return err
	}
	return c.writeReply(raw, func(out io.Writer) {
		fmt.Fprintf(out, "%s %s", r.ID, r.State)
		if r.Effect != "" {
			fmt.Fprintf(out, " (%s)", r.Effect)
		}
		if r.Reason != "" {
			fmt.Fprintf(out, ": %s", node.EscapeDisplay(r.Reason))
		}
		fmt.Fprintln(out)
	})
}

// decide sends a decision. If an approval answers not_caught_up (this
// machine has not checked the room's log with another member since it
// started), it shows the risk on warn and asks again; only a second
// "yes" repeats the approval with not_caught_up_ok, which is recorded.
func decide(send func(localapi.ConfirmReq) (localapi.ConfirmResp, []byte, error), askYes func(string) bool, warn io.Writer,
	q localapi.ConfirmReq) (localapi.ConfirmResp, []byte, error) {
	r, raw, err := send(q)
	if err != nil || !q.Approve || r.Reason != node.ReasonNotCaughtUp {
		return r, raw, err
	}
	fmt.Fprintf(warn, "\nWARNING: %s\n\n", node.NotCaughtUpWarning)
	if !askYes("Approve anyway, accepting this risk? Type yes: ") {
		return r, raw, errors.New("nothing decided; the request still waits")
	}
	q.NotCaughtUpOK = true
	return send(q)
}
