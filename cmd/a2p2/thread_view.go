package main

import (
	"fmt"
	"io"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
)

// threadBudget is the byte budget of one thread view: the one given with
// --max-bytes, else the default an agent's inbox page has.
type threadBudget struct {
	bytes int
	given bool
}

func (b threadBudget) apply(req *localapi.ThreadReq, features []string) error {
	ends := localapi.RequireFeatures(features, localapi.FeatureThreadEnds)
	if req.Before != "" {
		if ends != nil {
			return ends
		}
		if b.given && b.bytes == 0 {
			return flagError("--before needs a byte budget: leave out --max-bytes 0")
		}
	}
	if b.given {
		if b.bytes > 0 {
			if err := localapi.RequireFeatures(features, localapi.FeatureThreadMaxBytes); err != nil {
				return err
			}
		}
		req.MaxBytes = b.bytes
	} else if ends == nil && (req.After == "" || req.Before != "") {
		// after alone reads all that follows, and the person reads it all.
		page := localapi.InboxReq{Agent: req.Agent}
		agentPage(&page)
		req.MaxBytes, req.Soft = page.MaxBytes, page.MaxBytes > 0
		if req.Before != "" && req.MaxBytes == 0 {
			return flagError("--before needs --max-bytes N")
		}
	}
	req.Ends = req.MaxBytes > 0 && ends == nil
	return nil
}

// command is the a2p2 command that reads what a view left out.
func (b threadBudget) command(req localapi.ThreadReq, after, before string) string {
	s := fmt.Sprintf("a2p2 inbox %s --thread %s --after %s", actorFlag(req.Agent), display.EscapeDisplay(req.ID), display.EscapeDisplay(after))
	if before != "" {
		s += " --before " + display.EscapeDisplay(before)
	}
	// With before, a command without a budget gets the default again.
	if b.given || before == "" {
		s += fmt.Sprintf(" --max-bytes %d", req.MaxBytes)
	}
	return s
}

func printThread(out io.Writer, th localapi.Entries, req localapi.ThreadReq, b threadBudget, as string) {
	for i, e := range th.Entries {
		printEntry(out, e, as, false)
		if g := th.Gap; i == 0 && g != nil && g.Before != "" {
			fmt.Fprintf(out, "(%d messages left out here: run %s)\n", g.Omitted, b.command(req, g.After, g.Before))
		}
	}
	// With no room for a newest message the view goes on forward, like any other.
	if !th.More || th.Gap != nil && th.Gap.Before != "" || len(th.Entries) == 0 {
		return
	}
	last := entryID(th.Entries[len(th.Entries)-1])
	if req.Before != "" {
		fmt.Fprintf(out, "(more left out in between: run %s)\n", b.command(req, last, req.Before))
		return
	}
	fmt.Fprintf(out, "(more in thread: run %s)\n", b.command(req, last, ""))
}
