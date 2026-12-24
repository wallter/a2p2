package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

const secretMinTTL = time.Millisecond

const secretUsage = "a2p2 secret send --room R (--to-machine ID[,ID]... | --room-members) [--ttl 30m] [--text T] < FILE | " +
	"a2p2 secret exec ID [--room R] --env VAR -- CMD [ARGS...] | a2p2 secret list | a2p2 secret revoke ID [--room R]"

func secretCmd(c *cmd, args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		if err := c.fs.Parse(args); err != nil {
			return errUsage
		}
		return usagef(secretUsage)
	}
	sub, rest := args[0], args[1:]
	c.sub = "secret"
	switch sub {
	case "send":
		return secretSend(c, rest)
	case "exec":
		return secretExec(c, rest)
	case "list":
		return secretList(c, rest)
	case "revoke":
		return secretRevoke(c, rest)
	}
	return usagef(secretUsage)
}

func secretSend(c *cmd, args []string) error {
	room := c.scopeFlag("room", "room label or id")
	var machines multi
	c.fs.Var(&machines, "to-machine", "machine id of the room that may receive it (repeatable, or comma separated)")
	members := c.fs.Bool("room-members", false, "every other machine in the room now")
	ttl := c.fs.Duration("ttl", node.SecretDefaultTTL, "how long it lives, at most 24h")
	text := c.fs.String("text", "", "the line the room sees (default: a neutral note)")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	var to []string
	for _, m := range machines {
		for _, p := range strings.Split(m, ",") {
			if p = strings.TrimSpace(p); p != "" {
				to = append(to, p)
			}
		}
	}
	switch {
	case c.fs.NArg() > 0:
		return usagef("a2p2 secret send takes the secret on stdin, not as an argument: %s", secretUsage)
	case *room == "":
		return usagef("--room is required: a2p2 secret send --room R ...")
	case *members == (len(to) > 0):
		return usagef("name the machines with --to-machine ID, or use --room-members, not both and not neither")
	case *ttl < secretMinTTL || *ttl > node.SecretMaxTTL:
		return usagef("--ttl is a time such as 30m, from %s to %s", secretMinTTL, node.SecretMaxTTL)
	case c.isTerminal():
		return usagef("pipe the secret in on stdin so it is never typed as an argument: a2p2 secret send ... < FILE")
	}
	raw, err := io.ReadAll(io.LimitReader(c.reader(), wire.SecretMaxBytes+1))
	defer clear(raw)
	switch {
	case err != nil:
		return err
	case len(raw) > wire.SecretMaxBytes:
		return flagError(fmt.Sprintf("the secret is over %d bytes", wire.SecretMaxBytes))
	}
	data := trimOneNewline(raw)
	if len(data) == 0 {
		return usagef("stdin is empty: pipe the secret in, for example a2p2 secret send ... < FILE")
	}
	if *text != "" {
		matched := false
		checkForms := func(src []byte) {
			for _, f := range node.SecretForms(src) {
				if !matched && strings.Contains(*text, string(f)) {
					matched = true
				}
				clear(f)
			}
		}
		checkForms(raw)
		if len(data) != len(raw) {
			checkForms(data)
		}
		if matched {
			return usagef("--text holds the secret in some form: use other words")
		}
	}
	me, err := c.who("secret send", true)
	if err != nil {
		return err
	}
	req := localapi.SecretSendReq{Agent: me, Room: *room, Text: *text, ToMachines: to, RoomMembers: *members,
		TTLMS: ttl.Milliseconds(), Data: data}
	var r localapi.SecretSendResp
	return c.call("secret_send", req, &r, func(out io.Writer) {
		fmt.Fprintf(out, "message %s\nsecret %s\n", node.ShortID(r.ID), r.Secret)
		fmt.Fprintf(c.stderr(), "held here for %d machine(s) until %s; delivery happens in the background, a2p2 secret list shows it\n",
			len(r.Machines), r.Expires.Local().Format(time.TimeOnly))
	})
}

func trimOneNewline(b []byte) []byte {
	if b, ok := bytes.CutSuffix(b, []byte("\r\n")); ok {
		return b
	}
	b, _ = bytes.CutSuffix(b, []byte("\n"))
	return b
}

func secretList(c *cmd, args []string) error {
	if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() > 0 {
		return usagef("a2p2 secret list: takes no arguments")
	}
	var r localapi.SecretListResp
	return c.call("secret_list", localapi.Empty{}, &r, func(out io.Writer) {
		if len(r.Secrets) == 0 {
			fmt.Fprintln(out, "No secrets held.")
			return
		}
		tw := tabwriter.NewWriter(out, 2, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ROOM\tMESSAGE\tROLE\tEXPIRES IN\tMACHINES\tDELIVERY")
		for _, e := range r.Secrets {
			room := e.RoomLabel
			if room == "" {
				room = node.ShortID(e.Room)
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", display.EscapeDisplay(room), node.ShortID(e.Msg), e.Role,
				time.Until(e.Expires).Round(time.Second), shortNodes(e.Allowed), secretEvents(e.Events))
		}
		tw.Flush()
	})
}

func shortNodes(ns []string) string {
	var out []string
	for _, n := range ns {
		out = append(out, core.ShortNode(n))
	}
	if len(out) == 0 {
		return "-"
	}
	return strings.Join(out, ",")
}

func secretEvents(es []localapi.SecretEvent) string {
	var out []string
	for _, e := range es {
		if e.Kind != node.SecretEventPutAttempted {
			out = append(out, e.Kind+":"+core.ShortNode(e.Machine))
		}
	}
	if len(out) == 0 {
		return "-"
	}
	return strings.Join(out, " ")
}

func secretRevoke(c *cmd, args []string) error {
	room := c.scopeFlag("room", "room label or id, when the id is not enough")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	if c.fs.NArg() != 1 {
		return usagef("a2p2 secret revoke ID [--room R]: give the message id or the secret id")
	}
	me, err := c.who("secret revoke", true)
	if err != nil {
		return err
	}
	var r localapi.SecretRevokeResp
	return c.call("secret_revoke", localapi.SecretRefReq{Agent: me, Room: *room, Ref: c.fs.Arg(0)}, &r, func(out io.Writer) {
		if r.Already {
			fmt.Fprintf(out, "message %s was already withdrawn; the local copy of the secret is dropped\n", node.ShortID(r.Msg))
			return
		}
		fmt.Fprintf(out, "withdrew message %s and dropped the local copy of the secret\n", node.ShortID(r.Msg))
	})
}

var errSecretNul = errors.New("the secret holds a NUL byte, which an environment variable cannot carry")
