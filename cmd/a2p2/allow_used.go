package main

// What an agent does under a permission that a person gave with a2p2 allow setup.

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

func (c *cmd) asAgent() bool {
	_, env := agentShell()
	return env != "" || !c.isTerminal()
}

func (c *cmd) agentName() (string, error) {
	h, _ := agentShell()
	switch name := getenv("A2P2_NAME"); {
	case *c.as != "":
		return *c.as, nil
	case name != "":
		return name, nil
	case h != "":
		a, err := c.registerActor("allow", false)
		return a.Label, err
	}
	return "script", nil
}

func notAllowed(err error) bool {
	var e *localapi.Error
	return errors.As(err, &e) && e.Code == node.ErrorNoPermission
}

func personNeeded(words ...string) error {
	return refusal(node.ErrorNotAllowed, "only a person can do this, at a terminal; ask yours to run: %s", shellLine(words))
}

func shellLine(words []string) string {
	out := make([]string, 0, len(words))
	for _, w := range words {
		switch {
		case w != "" && strings.Trim(w, plainShell) == "":
			out = append(out, w)
		case strings.ContainsFunc(w, unicode.IsControl):
			out = append(out, "'...'")
		default:
			out = append(out, "'"+strings.ReplaceAll(w, "'", `'\''`)+"'")
		}
	}
	return strings.Join(out, " ")
}

const plainShell = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789@%+=:,./_-"

func allowedInvite(c *cmd, room string) (ok bool, err error) {
	var inv localapi.InviteResp
	by, err := c.agentName()
	if err != nil {
		return true, err
	}
	err = c.call("allow/invite", localapi.AllowInviteReq{By: by, Room: room}, &inv, func(out io.Writer) {
		fmt.Fprintln(out, inv.Token)
		fmt.Fprintf(c.stderr(), "\nMade under a permission of the person here: for an ordinary member, without earlier messages. One use, expires %s.\n"+
			"It is approved without asking anybody. Send it privately, and give it to a2p2 join on the other computer on standard input.\n",
			clock(inv.Expires))
	})
	var e *localapi.Error
	if notAllowed(err) || errors.As(err, &e) && e.Code == node.ErrorNotFound {
		return false, nil
	}
	return true, err
}

const inviteOnStdin = "give the invite to a2p2 join on standard input: as an argument it shows in process lists and shell history"

func allowedJoin(c *cmd, cl *localapi.Client, token string, noWait bool) (ok bool, err error) {
	var ps localapi.PermissionsResp
	if err := cl.Call(c.ctx, "allow/list", localapi.Empty{}, &ps); err != nil {
		if notAllowed(err) {
			return false, nil
		}
		return true, err
	}
	open := false
	for _, p := range ps.Permissions {
		open = open || p.Open && p.Kind == "join"
	}
	if !open {
		return false, nil
	}
	if token != "" && token != "-" {
		return true, usagef("%s", inviteOnStdin)
	}
	by, err := c.agentName()
	if err != nil {
		return true, err
	}
	req := localapi.AllowJoinReq{By: by, Token: c.ask("")}
	return true, waitJoin(c, noWait, func(waitMS int64, o *localapi.AcceptResp) ([]byte, error) {
		req.WaitMS = waitMS
		return cl.CallRaw(c.ctx, "allow/join", req, o)
	}, func(o localapi.AcceptResp) string {
		if o.State != wire.JoinStateSigned {
			return joinPendingText
		}
		// The room is held here now, so the daemon knows its label.
		var rs localapi.RoomsResp
		if cl.Call(c.ctx, "room/list", localapi.RoomListReq{Room: o.Room}, &rs) == nil && len(rs.Rooms) == 1 {
			return joinText(o, rs.Rooms[0].Label)
		}
		return joinText(o, "")
	})
}
