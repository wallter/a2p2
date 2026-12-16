package main

// a2p2 trace: which machines reported a copy of a message and who handled it; --wait returns on the next new report.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func traceCmd(c *cmd, args []string) error {
	wait := c.fs.Int("wait", 0, "wait up to this many seconds (at most 120) for a new copy report or handled report")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() != 1 {
		return usagef("a2p2 trace ID [--wait SECONDS]: ID is one message id, as inbox and history show it")
	}
	if _, err := waitSeconds(*wait); err != nil {
		return err
	}
	return trace(c, c.fs.Arg(0), time.Duration(*wait)*time.Second)
}

// trace prints the latest successful answer, including on a quiet timeout.
func trace(c *cmd, id string, wait time.Duration) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	raw, t, err := readTrace(c.ctx, cl, id, wait)
	if err != nil {
		return err
	}
	if *c.json {
		_, err := os.Stdout.Write(raw)
		return err
	}
	printTrace(os.Stdout, t)
	return nil
}

// readTrace pins the full ID and initial reporters. A prefix could become
// ambiguous, and losing a reporter does not make its return news.
func readTrace(parent context.Context, cl rawClient, id string, wait time.Duration) ([]byte, localapi.TraceResp, error) {
	var t localapi.TraceResp
	raw, err := cl.CallRaw(parent, "trace", localapi.IDReq{ID: id}, &t)
	if err != nil || wait <= 0 || len(t.Handled) > 0 {
		return raw, t, err
	}
	ctx, cancel := context.WithTimeout(parent, wait)
	defer cancel()
	deadline, _ := ctx.Deadline()
	req := localapi.IDReq{ID: t.ID}
	known := make(map[string]bool, len(t.Copies))
	for _, cp := range t.Copies {
		known[cp.Node] = true
	}
	for {
		// Leave the last call time to answer even for --wait 1. Once
		// inside that margin, wait out the deadline without polling.
		var poll <-chan time.Time
		if left := time.Until(deadline) - 100*time.Millisecond; left > 0 {
			poll = time.After(min(time.Second, left))
		}
		select {
		case <-ctx.Done():
			if err := parent.Err(); err != nil {
				return nil, localapi.TraceResp{}, err
			}
			return raw, t, nil
		case <-poll:
		}
		var next localapi.TraceResp
		data, err := cl.CallRaw(ctx, "trace", req, &next)
		if err != nil {
			if ctx.Err() == context.DeadlineExceeded && parent.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
				return raw, t, nil
			}
			return nil, localapi.TraceResp{}, err
		}
		raw, t = data, next
		if traceChanged(known, t) {
			return raw, t, nil
		}
	}
}

func traceChanged(known map[string]bool, now localapi.TraceResp) bool {
	if len(now.Handled) > 0 {
		return true
	}
	for _, cp := range now.Copies {
		if !known[cp.Node] {
			return true
		}
	}
	return false
}

// The words for a copy report and for the state of a message's text; the
// page (app.js, openTrace) uses the same ones.
const copyReportWords = "machines that reported holding the author's messages up to this one, as this machine observed"

var textWords = map[string]string{
	store.ReasonLive:        "available on this machine",
	store.ReasonMissing:     "waiting for a copy",
	store.ReasonNotAdmitted: "outside this machine's permitted room history",
	store.ReasonWithdrawn:   "withdrawn by its author",
	store.ReasonExpired:     "expired (text is kept 30 days)",
}

// recipientWords says what this machine knows of one addressee: for an
// agent here, whether its label is registered and whether it read the
// message; for another machine's agent only that its state is not here.
func recipientWords(r localapi.Recipient) string {
	if !r.FromThisMachine || r.Known == nil {
		return "on another machine (this machine cannot tell whether it read it; see copy and handled reports)"
	}
	switch {
	case !*r.Known:
		return "recipient known here: no (no agent of that name has registered on this machine)"
	case r.EditRead != nil && *r.EditRead:
		return "recipient known here: yes; latest edit confirmed"
	case r.EditRead != nil && r.Read != nil && *r.Read:
		return "recipient known here: yes; latest edit unconfirmed"
	case r.Read != nil && *r.Read:
		return "recipient known here: yes; read"
	}
	return "recipient known here: yes; not read yet"
}

func printTrace(w io.Writer, t localapi.TraceResp) {
	reason := t.Reason
	if s, ok := textWords[reason]; ok {
		reason = s
	}
	header := "saved on this machine"
	if !t.Saved {
		header = "not held on this machine"
	}
	fmt.Fprintf(w, "message  %s\nroom     %s\n", t.ID, t.Room)
	if t.From != "" {
		fmt.Fprintf(w, "from     %s%s\n", node.EscapeDisplay(t.From), marks(t.From, t.FromThisMachine, t.IDShared))
	}
	fmt.Fprintf(w, "header   %s\ntext     %s\n", header, reason)
	for _, r := range t.To {
		fmt.Fprintf(w, "to       %s%s  %s\n", node.EscapeDisplay(r.Agent), marks(r.Agent, r.FromThisMachine, r.IDShared), recipientWords(r))
	}
	if len(t.ConflictingIDs) > 0 {
		fmt.Fprintln(w, "conflict  The same key signed different records at the same position. Copy reports cannot tell which record a machine holds.")
		for _, id := range t.ConflictingIDs {
			fmt.Fprintf(w, "  refused %s\n", node.EscapeDisplay(id))
		}
	}
	if len(t.Copies) == 0 {
		fmt.Fprintln(w, "copy reports: none yet")
	} else {
		fmt.Fprintln(w, "copy reports ("+copyReportWords+"):")
	}
	for _, cp := range t.Copies {
		member := "member now"
		if !cp.Member {
			member = "not a member now"
		}
		fmt.Fprintf(w, "  %s (%s), observed %s\n", machineShown(cp.Node, cp.IDShared), member, clock(cp.At))
	}
	if len(t.Handled) == 0 {
		fmt.Fprintln(w, "handled: no report yet")
	} else {
		fmt.Fprintln(w, "handled reports (time signed by the agent's machine):")
	}
	for _, h := range t.Handled {
		fmt.Fprintf(w, "  by %s%s at %s\n", node.EscapeDisplay(h.Agent), marks(h.Agent, h.FromThisMachine, h.IDShared), clock(h.At))
	}
	if len(t.Files) > 0 {
		fmt.Fprintln(w, "files (what this machine holds; each member's last answer, as this machine observed it):")
	}
	for _, f := range t.Files {
		fmt.Fprintf(w, "  %s  %s  %s  sha384 %s\n", node.EscapeDisplay(f.Name), sizeText(f.Size), node.EscapeDisplay(f.State), node.EscapeDisplay(f.SHA384))
		for _, h := range f.Holders {
			fmt.Fprintf(w, "    %s answered %s at %s\n", holderMachine(h), node.EscapeDisplay(h.Answer), clock(h.At))
		}
	}
}
