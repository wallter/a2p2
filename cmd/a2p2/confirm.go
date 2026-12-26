package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func confirm(c *cmd, args []string) error {
	decline := c.fs.Bool("decline", false, "decline instead of approving")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() > 1 {
		return usagef("a2p2 confirm [ID] [--decline]: one request id at a time; a2p2 confirm alone lists the pending ones")
	}
	var qs localapi.RequestsResp
	id := c.fs.Arg(0)
	if id == "" && !c.asAgent() && !*c.json {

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
	if c.asAgent() {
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
	q, err := findRequest(qs.Requests, id)
	if err != nil {
		return err
	}
	printTerms(c.stderr(), q)
	return decideShown(c, cl, q, *decline)
}

// errNotDecided is a question about a request that got no yes.
var errNotDecided = errors.New("nothing decided")

// decideShown asks for the typed yes to a request whose terms were just shown,
// and decides it.
func decideShown(c *cmd, cl *localapi.Client, q localapi.Request, decline bool) error {
	id, verb := q.ID, "Approve"
	if decline {
		verb = "Decline"
	}
	if !c.askYes(verb + " request " + id + "? Type yes: ") {
		return errNotDecided
	}
	send := func(q localapi.ConfirmReq) (localapi.ConfirmResp, []byte, error) {
		var r localapi.ConfirmResp
		raw, err := cl.CallRaw(c.ctx, "confirm", q, &r)
		return r, raw, err
	}

	r, raw, err := decide(send, c.askYes, c.stderr(), localapi.ConfirmReq{ID: id, Approve: !decline, Terms: q.Terms, Text: q.Text})
	var ue *localapi.Error
	if errors.As(err, &ue) && ue.Msg == node.RequestChangedText {
		return errors.New("request " + id + " changed since it was shown; nothing was decided. Run a2p2 confirm " + id + " again to see it as it is now")
	}
	if err != nil {
		return err
	}
	return c.writeReply(raw, func(out io.Writer) {
		if (q.Action == node.ActionAdmit || q.Action == node.ActionAdmitAdmin) && r.State == store.RequestApproved && r.Reason == "" {
			name := approvalText(display.Isolate(display.EscapeDisplay(q.Name)), "  ")
			label := heldRoomLabel(c.ctx, cl, q.Room)
			fmt.Fprintf(out, "%s joined %s (request %s approved)\nSay hello: %s\n", name,
				approvalText(roomText(label, q.Room), "  "), r.ID, hello(label, q.Room))
			return
		}
		fmt.Fprintf(out, "%s %s", r.ID, r.State)
		if r.Effect != "" {
			fmt.Fprintf(out, " (%s)", r.Effect)
		}
		if r.Reason != "" {
			fmt.Fprintf(out, ": %s", display.EscapeDisplay(r.Reason))
		}
		fmt.Fprintln(out)
	})
}

func decide(send func(localapi.ConfirmReq) (localapi.ConfirmResp, []byte, error), askYes func(string) bool, warn io.Writer,
	q localapi.ConfirmReq) (localapi.ConfirmResp, []byte, error) {
	r, raw, err := send(q)
	if err != nil || !q.Approve || r.Reason != node.ReasonNotCaughtUp {
		return r, raw, err
	}
	fmt.Fprintf(warn, "\nWARNING: %s\n\n", node.NotCaughtUpWarning)
	if !askYes("Approve anyway, accepting this risk? Type yes: ") {
		return r, raw, fmt.Errorf("%w; the request still waits", errNotDecided)
	}
	q.NotCaughtUpOK = true
	return send(q)
}

// findRequest is the waiting request an ID, or the start of one, names.
func findRequest(qs []localapi.Request, id string) (localapi.Request, error) {
	var hit []localapi.Request
	for _, q := range qs {
		if q.ID == id {
			return q, nil
		}
		hex, start := strings.TrimPrefix(q.ID, "q_"), strings.TrimPrefix(id, "q_")
		if len(start) >= node.MinMachinePrefix && strings.HasPrefix(hex, start) {
			hit = append(hit, q)
		}
	}
	switch len(hit) {
	case 1:
		return hit[0], nil
	case 0:
		return localapi.Request{}, refusal(node.ErrorNotFound, "no request %s is waiting; run a2p2 confirm to list them", display.EscapeDisplay(id))
	}
	return localapi.Request{}, refusal(node.ErrorInvalid, "%s names %d requests; give more of the ID", display.EscapeDisplay(id), len(hit))
}

// decideOrDrop asks about a request that this command just made. Without a yes
// it declines it, so that nothing stays behind.
func decideOrDrop(c *cmd, cl *localapi.Client, q localapi.Request) error {
	err := decideShown(c, cl, q, false)
	if !errors.Is(err, errNotDecided) {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx), stopCallTimeout) // also after Ctrl-C
	defer cancel()
	if cl.Call(ctx, "confirm", localapi.ConfirmReq{ID: q.ID, Terms: q.Terms, Text: q.Text}, nil) == nil {
		return errors.New(nothingChanged)
	}
	still := "the request still waits. To drop it: a2p2 confirm " + q.ID + " --decline"
	if c.halted != nil {
		c.halted = c.stopFor(still)
	}
	return errors.New("nothing decided; " + still)
}
