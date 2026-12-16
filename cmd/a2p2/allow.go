package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

const allowUsage = "a2p2 allow setup --room ROOM [--machine ID]... [--machines N] [--for TIME] [--listen ADDR] | " +
	"a2p2 allow setup --join --from ID [--for TIME] | a2p2 allow list | a2p2 allow stop [ID] | a2p2 allow dismiss [ID]"

// allowCmd gives, lists, stops and dismisses setup permissions (D98): what
// a person allows agents on this computer to do while nobody is there, to
// connect two computers. All but the list are a person's acts: at a
// terminal, never in an agent's shell, and with no --person way around it.
func allowCmd(c *cmd, args []string) error {
	var machines multi
	room := c.fs.String("room", "", "setup: the room other computers may join; this computer is its only admin")
	join := c.fs.Bool("join", false, "setup: on the computer that joins, accept one invite")
	from := c.fs.String("from", "", "setup --join: the full id of the computer with the room")
	c.fs.Var(&machines, "machine", "setup --room: the full id of a computer that may join (repeat for several)")
	places := c.fs.Int("machines", 0, "setup --room: how many computers may join, when none is named (default 1)")
	lasts := c.fs.String("for", "", "setup: how long, such as 1h or 3d (default 1h, at most 7d; over 1h needs --machine)")
	listen := c.fs.String("listen", daemon.DefaultListen, "setup --room: the address to listen on, if networking is off")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	sub, rest := c.fs.Arg(0), c.fs.Args()
	switch {
	case *c.person || c.asSet():
		return usagef("a2p2 allow is the person's own at a terminal; it takes no --person and no --as")
	case sub == "list" && len(rest) == 1:
		var r localapi.PermissionsResp
		return c.call("allow/list", localapi.Empty{}, &r, func(out io.Writer) {
			if len(r.Permissions) == 0 {
				fmt.Fprintln(out, "No permissions given.")
			}
			printPermissions(out, r.Permissions)
		})
	case (sub == "stop" || sub == "dismiss") && len(rest) <= 2:
		if err := personAtTerminal("allow " + sub); err != nil {
			return err
		}
		if sub == "stop" {
			return allowStop(c, c.fs.Arg(1))
		}
		return allowDismiss(c, c.fs.Arg(1))
	case sub != "setup" || len(rest) != 1 || *join == (*room != "") || *join && (len(machines) > 0 || *places != 0) || !*join && *from != "":
		return usagef(allowUsage)
	}
	if err := personAtTerminal("allow setup"); err != nil {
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

// allowSeconds reads a time as 90m, 12h or 3d; "" is the daemon's default.
func allowSeconds(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if days, ok := strings.CutSuffix(s, "d"); ok {
		var n int
		// The daemon checks the limit; here only that it cannot overflow.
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

// allowSetup shows what the permission allows, asks, and gives it. This
// computer's id comes first, also when the request is then refused, since
// the command on the other computer needs it.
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
	fmt.Fprintf(os.Stderr, "This computer's full id, for %s on the other computer:\n  %s\n\n", other, st.Node)
	var o localapi.AllowOfferResp
	if err := cl.Call(c.ctx, "allow/offer", req, &o); err != nil {
		return err
	}
	// Text is the daemon's, with names from other machines escaped in it.
	fmt.Fprintln(os.Stderr, o.Text)
	if !req.Join && len(req.Machines) == 0 {
		fmt.Fprintln(os.Stderr, "Whoever holds such an invite can use it. Naming the computer with --machine prevents that.")
	}
	fmt.Fprintln(os.Stderr, "Any program running as you can use a permission, not only the agent you have in mind.")
	if !askYes("Allow this? Type yes: ") {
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
		fmt.Fprintln(out, "Stopped. What was set up under it stays: a computer that was let in is a member until a2p2 room remove ROOM MACHINE,\n"+
			"and networking that is on stays on until a2p2 net off. Networking it turned on without being used is off again.")
	})
}

// allowDismiss shows the records and dismisses them as shown.
func allowDismiss(c *cmd, id string) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	var r localapi.PermissionsResp
	if err := cl.Call(c.ctx, "allow/list", localapi.Empty{}, &r); err != nil {
		return err
	}
	var out replyOutput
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

// printPermissions shows records; the daemon escaped the names in them.
func printPermissions(out io.Writer, ps []localapi.Permission) {
	for _, p := range ps {
		fmt.Fprintf(out, "%s  %s\n", p.ID, p.Title)
		for _, l := range p.Lines {
			fmt.Fprintln(out, "  "+l)
		}
	}
}

// ---- an agent, under a permission ----

// asAgent reports whether this is no person's terminal: an agent's shell,
// or no terminal at all. Only then is a permission looked for; a person
// decides for themselves, as before.
func asAgent() bool {
	_, env := agentShell()
	return env != "" || !terminal()
}

// agentName is the label recorded with what an agent does under a
// permission: the one its a2p2 tools use by default. It proves nothing.
func (c *cmd) agentName() string {
	h, _ := agentShell()
	switch name := getenv("A2P2_NAME"); {
	case *c.as != "":
		return *c.as
	case name != "":
		return name
	case h != "":
		return h + "-" + agentDirName()
	}
	return "script"
}

// notAllowed reports whether err says that no permission covers the act,
// as a daemon from before permissions says of every one.
func notAllowed(err error) bool {
	var e *localapi.Error
	return errors.As(err, &e) && (e.Code == node.ErrorNoPermission || e.Unknown) || localapi.IsVersion(err)
}

// personNeeded is a refusal away from a terminal: what is needed, and the
// exact command line the person runs there, arguments and all (D98: it
// never names a command that would let an agent decide it, nor suggests a
// way around the terminal).
func personNeeded(words ...string) error {
	return errors.New("only a person can do this, at a terminal; ask yours to run: " + shellLine(words))
}

// shellLine is words as one line a person can paste into a POSIX shell
// and get exactly those words: a word of anything but plain characters is
// single-quoted, so an argument the caller chose cannot add shell syntax.
// A word with a control character is not shown at all.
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

// plainShell are the characters a word may hold and need no quotes.
const plainShell = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789@%+=:,./_-"

// allowedInvite prints an invite made under a permission for room. ok is
// false when there is none, and nothing was done.
func allowedInvite(c *cmd, room string) (ok bool, err error) {
	var inv localapi.InviteResp
	err = c.call("allow/invite", localapi.AllowInviteReq{By: c.agentName(), Room: room}, &inv, func(out io.Writer) {
		fmt.Fprintln(out, inv.Token)
		fmt.Fprintf(os.Stderr, "\nMade under a permission of the person here: for an ordinary member, without earlier messages. One use, expires %s.\n"+
			"It is approved without asking anybody. Send it privately, and give it to a2p2 join on the other computer on standard input.\n",
			clock(inv.Expires))
	})
	var e *localapi.Error
	if notAllowed(err) || errors.As(err, &e) && e.Code == node.ErrorNotFound {
		return false, nil // a room not here yet has no permission, and the plain invite makes it
	}
	return true, err
}

// allowedJoin joins under a permission. ok is false when none is open, and
// nothing was done. The invite is read from standard input only: an
// argument shows in process lists and shell history.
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
	req := localapi.AllowJoinReq{By: c.agentName(), Token: ask("")}
	return true, waitJoin(c, noWait, func(waitMS int64, o *localapi.AcceptResp) ([]byte, error) {
		req.WaitMS = waitMS
		return cl.CallRaw(c.ctx, "allow/join", req, o)
	}, joinTokenText)
}
