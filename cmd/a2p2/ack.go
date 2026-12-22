package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func ack(c *cmd, args []string) error {
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	ids := c.fs.Args()
	if len(ids) == 0 {
		return usagef("a2p2 ack ID...: the ids of messages you read in inbox; ack reports them handled and takes no note (to say something, run a2p2 send --reply-to ID TEXT)")
	}
	// Of several arguments, each must look like an id, so that a note after
	// the id is refused before anything is reported.
	if len(ids) > 1 && slices.ContainsFunc(ids, func(id string) bool { return !looksLikeID(id) }) {
		return usagef("a2p2 ack ID...: ack takes only message IDs and no note; to say something, run a2p2 send --reply-to ID TEXT")
	}
	me, err := c.who("ack", true)
	if err != nil {
		return err
	}
	if len(ids) > 1 {
		return ackEach(c, me, ids)
	}
	var r localapi.AckResp
	return c.call("ack", localapi.AckReq{Agent: me, ID: ids[0]}, &r, func(out io.Writer) { fmt.Fprintln(out, ackText(r)) })
}

func looksLikeID(s string) bool {
	return len(s) >= node.MinIDPrefix && core.IsLowerHex(strings.ToLower(s))
}

// ackEach reports every id it can, one line each, and then fails with the
// ids the daemon refused. It stops at the first id the daemon could not deal
// with at all; that error names the id and keeps the refusals before it.
func ackEach(c *cmd, me string, ids []string) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	return ackIDs(ids, *c.json, os.Stdout, func(id string) (r localapi.AckResp, err error) {
		err = cl.Call(c.ctx, "ack", localapi.AckReq{Agent: me, ID: id}, &r)
		return r, err
	})
}

// ackLine is the --json line of one of several ids: its report or its refusal.
type ackLine struct {
	ID      string `json:"id"`
	Handled string `json:"handled,omitempty"`
	Already bool   `json:"already,omitempty"`
	Error   string `json:"error,omitempty"`
	Code    string `json:"code,omitempty"`
}

func ackIDs(ids []string, asJSON bool, out io.Writer, call func(id string) (localapi.AckResp, error)) error {
	var refused *localapi.Error
	var reasons []string
	for _, id := range ids {
		r, err := call(id)
		line := ackLine{ID: id, Handled: r.Handled, Already: r.Already}
		if err != nil {
			reasons = append(reasons, id+": "+err.Error())
			var le *localapi.Error
			if !errors.As(err, &le) || le.Code == node.ErrorUnavailable || le.Code == node.ErrorInternal {
				return ackFailed(err, reasons)
			}
			if refused == nil {
				refused = le
			}
			line.Error, line.Code = le.Msg, le.Code
		}
		switch {
		case asJSON:
			err = newJSONEncoder(out).Encode(line)
		case err == nil:
			_, err = fmt.Fprintln(out, id, ackText(r))
		default:
			err = nil
		}
		if err != nil {
			return err
		}
	}
	if refused == nil {
		return nil
	}
	return ackFailed(refused, reasons)
}

// ackFailed is err, with its kind and exit code, saying every reason.
func ackFailed(err error, reasons []string) error {
	msg := strings.Join(reasons, "; ")
	var le *localapi.Error
	if !errors.As(err, &le) {
		return fmt.Errorf("%s%w", strings.TrimSuffix(msg, err.Error()), err)
	}
	all := *le
	all.Msg = msg
	return &all
}

func ackText(r localapi.AckResp) string {
	if r.Already {
		return "already reported handled, report " + node.ShortID(r.Handled)
	}
	return "handled, report " + node.ShortID(r.Handled)
}
