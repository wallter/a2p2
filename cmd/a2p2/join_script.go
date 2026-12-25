package main

// a2p2 join --person: a server or a bot joins by a script, with no terminal
// and no question (D236). The admin's side stays as it is.

import (
	"fmt"
	"io"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

// joinScript says whether nobody is asked. An agent's shell never gets that:
// text an agent read could bring an invite.
func (c *cmd) joinScript(token string) (bool, error) {
	if !*c.person {
		return false, nil
	}
	if _, env := agentShell(); env != "" {
		return false, refusal(node.ErrorNotAllowed, "a2p2 join --person is for the script that sets up a server, and this shell belongs to an agent (%s is set)", env)
	}
	if c.isTerminal() {
		return false, nil
	}
	if token != "" && token != "-" {
		return false, usagef("%s", inviteOnStdin)
	}
	return true, nil
}

// joinUnasked takes the place of the person's yes. Being an admin is not taken
// unseen: a room's admins decide who is in it.
func (c *cmd) joinUnasked(cl *localapi.Client, pv localapi.PreviewResp) error {
	if pv.Role != node.RoleMember {
		return refusal(node.ErrorNotAllowed, "this invite makes the computer an admin of the room, which a person accepts at a terminal; "+
			"for a script, ask for an invite without --admin")
	}
	return cl.Call(c.ctx, "register", localapi.RegisterReq{Harness: "human", Label: "human", Unattended: "join"}, &store.Agent{})
}

// joinedBefore answers a script that runs again, as after a restart.
func (c *cmd) joinedBefore(pv localapi.PreviewResp) error {
	o := localapi.AcceptResp{State: wire.JoinStateSigned, Room: pv.Room.ID, Role: pv.Role, Note: "The invite was used here before."}
	if *c.json {
		return newJSONEncoder(c.stdout()).Encode(o)
	}
	return c.writeReply(nil, func(out io.Writer) { fmt.Fprintln(out, joinText(o, pv.Room.Label)) })
}
