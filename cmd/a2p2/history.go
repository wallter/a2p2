package main

import (
	"fmt"
	"io"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func history(c *cmd, args []string) error {
	roomName := c.scopeFlag("room", "room label or id (default: local)")
	n := c.fs.Int("n", 50, fmt.Sprintf("how many messages (max %d)", node.MaxHistory))
	c.fs.IntVar(n, "limit", 50, "the same as -n")
	before := c.scopeFlag("before", "only messages before this message id")
	skipped := c.fs.Bool("skipped", false, "only what the acting agent's level kept out of its inbox (every room unless --room)")
	var from []string
	c.selector("from", "only messages from this author, LABEL or LABEL@MACHINE (repeatable: any of them)", func(s string) {
		from = append(from, s)
	})
	maxBytes := c.fs.Int("max-bytes", 0, "show only as many of the newest as fit N bytes (without the flag: an agent's inbox page; 0 means no limit)")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	word := ""
	switch c.fs.NArg() {
	case 0:
	case 1:
		word = c.fs.Arg(0)
	default:
		return usagef("a2p2 history [TEXT] [--room R] [-n N] [--before ID] [--skipped]: one word to search for")
	}
	if err := notNegative("-n", *n); err != nil {
		return err
	}
	if *skipped && (word != "" || len(from) > 0 || c.flagSet("max-bytes")) {
		return usagef("--skipped does not combine with TEXT, --from or --max-bytes")
	}
	if *maxBytes != 0 && (*maxBytes < node.MinInboxBytes || *maxBytes > node.MaxInboxBytes) {
		return flagError(fmt.Sprintf("--max-bytes takes 0 or %d to %d", node.MinInboxBytes, node.MaxInboxBytes))
	}

	me, err := c.optionalWho("history", *skipped)
	if err != nil {
		return err
	}
	c.warnHistoryLimit(*n)
	req := localapi.HistoryReq{Agent: me, Room: *roomName, Limit: *n, Before: *before, Skipped: *skipped, Match: word,
		From: from, MaxBytes: *maxBytes}
	// An agent reads a page, as of its inbox.
	if !c.flagSet("max-bytes") && actingAgent(me) != "" && !*skipped {
		harness, _ := agentShell()
		req.MaxBytes = node.AgentPageBytes(harness)
	}
	return showHistory(c, req, word != "")
}

func (c *cmd) warnHistoryLimit(n int) {
	if n > node.MaxHistory {
		fmt.Fprintf(c.stderr(), "note: -n %d exceeds the %d-message limit; showing at most %d\n", n, node.MaxHistory, node.MaxHistory)
	}
}

func showHistory(c *cmd, req localapi.HistoryReq, searching bool) error {
	as := actingAgent(req.Agent)
	var res localapi.Entries
	if err := c.call("history", req, &res, func(out io.Writer) {
		if len(res.Entries) == 0 {
			if searching {
				fmt.Fprintf(out, "No message holds %q.\n", req.Match)
				return
			}
			fmt.Fprintln(out, "No messages in this part of the room history.")
		}
		showRoom := req.Room == "" && (req.Skipped || searching)
		if res.More && len(res.Entries) > 0 {
			fmt.Fprintf(out, "(older ones did not fit --max-bytes %d: add --before %s for them)\n", req.MaxBytes, display.EscapeDisplay(res.Entries[0].ID))
		}
		for _, e := range res.Entries {
			printEntry(out, e, as, showRoom)
		}
	}); err != nil {
		return err
	}
	return c.delivered(req.Agent, res.Completed())
}
