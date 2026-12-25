package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

// allowFlags are the flags that go with each part of a2p2 allow.
var allowFlags = map[string]string{"setup": "room join from machine machines for listen", "remote": "computer may for",
	"device": "may for", "list": "", "stop": "", "dismiss": ""}

func allowCmd(c *cmd, args []string) error {
	var machines multi
	room := c.fs.String("room", "", "setup: the room other computers may join; this computer is its only admin")
	join := c.fs.Bool("join", false, "setup: on the computer that joins, accept one invite")
	from := c.fs.String("from", "", "setup --join: the full id of the computer with the room")
	c.fs.Var(&machines, "machine", "setup --room: the full id of a computer that may join (repeat for several)")
	places := c.fs.Int("machines", 0, "setup --room: how many computers may join, when none is named (default 1)")
	computer := c.fs.String("computer", "", "remote: the full id of your other computer (default: choose from a list)")
	may := c.fs.String("may", "see,write", "remote, device: see, or see,write")
	lasts := c.fs.String("for", "", "setup: how long, such as 1h or 3d (default 1h, at most 7d; over 1h needs --machine); remote, device: such as 30d (default 90d, at most 365d)")
	listen := c.fs.String("listen", daemon.DefaultListen, "setup --room: the address to listen on, if networking is off")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	sub := c.fs.Arg(0)
	if err := allowWritten(c, sub, *join, *room, *from, len(machines) > 0 || *places != 0); err != nil {
		return err
	}
	switch sub {
	case "list":
		var r localapi.PermissionsResp
		return c.call("allow/list", localapi.Empty{}, &r, func(out io.Writer) {
			if len(r.Permissions) == 0 {
				fmt.Fprintln(out, "No permissions given.")
			}
			printPermissions(out, r.Permissions)
		})
	case "stop", "dismiss":
		if err := c.personAtTerminal("allow " + sub); err != nil {
			return err
		}
		if sub == "stop" {
			return allowStop(c, c.fs.Arg(1))
		}
		return allowDismiss(c, c.fs.Arg(1))
	case "remote", "device":
		if err := c.personAtTerminal("allow " + sub); err != nil {
			return err
		}
		seconds, err := allowSeconds(*lasts)
		if err != nil {
			return err
		}
		req := localapi.AllowRemoteReq{Computer: *computer, May: strings.Split(*may, ","), Seconds: seconds}
		if sub == "device" {
			return allowDevice(c, req)
		}
		if req.Computer == "" {
			if req.Computer, err = chooseComputer(c); err != nil {
				return err
			}
		}
		return allowRemote(c, req)
	}
	if err := c.personAtTerminal("allow setup"); err != nil {
		return err
	}
	seconds, err := allowSeconds(*lasts)
	if err != nil {
		return err
	}
	req := localapi.AllowReq{Join: *join, Room: *room, Machines: machines, Places: *places, Seconds: seconds, Listen: *listen}
	if *join && *from != "" {
		req.Machines = []string{*from}
	}
	return allowSetup(c, req)
}

// allowWritten says which part of an a2p2 allow command is missing or too much.
func allowWritten(c *cmd, sub string, join bool, room, from string, named bool) error {
	wrong := func(format string, a ...any) error {
		entry := "allow"
		if sub == "remote" || sub == "device" {
			entry += " " + sub
		}
		return misused(entry, format, a...)
	}
	flags, known := allowFlags[sub]
	switch {
	case sub == "":
		return wrong("a2p2 allow needs one of setup, remote, device, list, stop or dismiss")
	case !known:
		return wrong("there is no a2p2 allow %s", sub)
	}
	var stray string
	c.fs.Visit(func(f *flag.Flag) {
		if f.Name != "json" && !slices.Contains(strings.Fields(flags), f.Name) {
			stray = f.Name
		}
	})
	most := 1
	if sub == "stop" || sub == "dismiss" {
		most = 2
	}
	switch {
	case stray != "":
		return wrong("--%s does not go with a2p2 allow %s", stray, sub)
	case c.fs.NArg() > most:
		return wrong("a2p2 allow %s does not take %q", sub, c.fs.Arg(most))
	case sub != "setup":
		return nil
	case join && room != "":
		return wrong("--room and --join do not go together")
	case !join && room == "":
		return wrong("a2p2 allow setup needs --room ROOM, or --join on the computer that joins")
	case join && named:
		return wrong("--machine and --machines go with --room, not with --join")
	case !join && from != "":
		return wrong("--from goes with --join")
	}
	return nil
}

func allowSeconds(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if days, ok := strings.CutSuffix(s, "d"); ok {
		var n int

		if n, err = strconv.Atoi(days); err == nil && n > 365 {
			err = strconv.ErrRange
		}
		d = time.Duration(n) * 24 * time.Hour
	}
	if err != nil || d < time.Second {
		return 0, usagef("--for is a time such as 30m, 1h or 3d")
	}
	return int64(d / time.Second), nil
}

func allowSetup(c *cmd, req localapi.AllowReq) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	st, err := cl.BriefStatus(c.ctx)
	if err != nil {
		return err
	}
	other := "--from"
	if req.Join {
		other = "--machine"
	}
	fmt.Fprintf(c.stderr(), "This computer's full id, for %s on the other computer:\n  %s\n\n", other, st.Node)
	var o localapi.AllowOfferResp
	if err := cl.Call(c.ctx, "allow/offer", req, &o); err != nil {
		return err
	}

	fmt.Fprintln(c.stderr(), o.Text)
	if !req.Join && len(req.Machines) == 0 {
		fmt.Fprintln(c.stderr(), "Whoever holds such an invite can use it. Naming the computer with --machine prevents that.")
	}
	fmt.Fprintln(c.stderr(), "Any program running as you can use a permission, not only the agent you have in mind.")
	if !c.askYes("Allow this? Type yes: ") {
		return errors.New("nothing allowed")
	}
	req.Expires, req.Text = o.Expires, o.Text
	var p localapi.Permission
	return c.call("allow/setup", req, &p, func(out io.Writer) {
		fmt.Fprintf(out, "Given: %s (%s).\na2p2 allow list shows what it was used for; a2p2 allow stop ends it.\n", p.Title, p.ID)
	})
}

func allowStop(c *cmd, id string) error {
	var r localapi.PermissionsResp
	return c.call("allow/stop", localapi.AllowStopReq{ID: id}, &r, func(out io.Writer) {
		printPermissions(out, r.Permissions)
		remote := func(p localapi.Permission) bool { return strings.HasPrefix(p.ID, node.GrantPrefix) }
		if slices.ContainsFunc(r.Permissions, remote) {
			fmt.Fprintln(out, "Stopped. The other computer or device can do nothing here any more; what it wrote stays. a2p2 allow remote or\n"+
				"a2p2 allow device gives it back; for a computer the same entry in config.json does not, one with another date does.")
		}
		if !slices.ContainsFunc(r.Permissions, func(p localapi.Permission) bool { return !remote(p) }) {
			return
		}
		fmt.Fprintln(out, "Stopped. What was set up under it stays: a computer that was let in is a member until a2p2 room remove ROOM MACHINE,\n"+
			"and networking that is on stays on until a2p2 net off. Networking it turned on without being used is off again.")
	})
}

func allowDismiss(c *cmd, id string) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	var r localapi.PermissionsResp
	if err := cl.Call(c.ctx, "allow/list", localapi.Empty{}, &r); err != nil {
		return err
	}
	out := replyOutput{w: c.stdout()}
	n := 0
	for _, p := range r.Permissions {
		if !p.New || id != "" && p.ID != id {
			continue
		}
		printPermissions(&out, []localapi.Permission{p})
		if out.err != nil {
			return out.err
		}
		if err := cl.Call(c.ctx, "allow/dismiss", localapi.AllowDismissReq{ID: p.ID, Rev: p.Rev}, &localapi.Empty{}); err != nil {
			return err
		}
		n++
	}
	if n == 0 {
		return errors.New("nothing to dismiss; a2p2 allow list shows every permission")
	}
	fmt.Fprintln(&out, "Dismissed. Anything that happens under an open permission is shown again.")
	return out.err
}

func printPermissions(out io.Writer, ps []localapi.Permission) {
	for _, p := range ps {
		fmt.Fprintf(out, "%s  %s\n", p.ID, p.Title)
		for _, l := range p.Lines {
			fmt.Fprintln(out, "  "+l)
		}
	}
}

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
		return true, usagef("give the invite to a2p2 join on standard input: as an argument it shows in process lists and shell history")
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
