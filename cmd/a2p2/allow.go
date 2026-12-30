package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/grants"
	"github.com/wallter/a2p2/internal/localapi"
)

func allowCmd(c *cmd, args []string) error {
	verb, args := verbOf(args)
	switch verb {
	case "pair":
		return allowPair(c, args)
	case "setup":
		return allowSetup(c, args)
	case "remote", "device":
		return allowOther(c, verb, args)
	case "list":
		if err := c.parseWords(args, 0); err != nil {
			return err
		}
		return allowList(c)
	case "stop":
		if err := c.parseWords(args, 1); err != nil {
			return err
		}
		if err := c.personAtTerminal("allow stop"); err != nil {
			return err
		}
		return allowStop(c, c.fs.Arg(0))
	case "":
		if err := c.parseWords(args, 0); err != nil {
			return err
		}
		return misused("allow", "a2p2 allow needs one of setup, pair, remote, device, list or stop")
	}
	return misused("allow", "there is no a2p2 allow %s", verb)
}

// allowOther lets another computer, or a phone or tablet, in.
func allowOther(c *cmd, verb string, args []string) error {
	req := localapi.AllowRemoteReq{}
	may, rights := "see,write", "see, or see,write"
	if verb == "remote" {
		c.fs.StringVar(&req.Computer, "machine", "", "the full id of your other computer (default: choose from a list)")
		rights += "; also approve, to answer permission prompts"
	}
	c.fs.StringVar(&may, "may", may, rights)
	lasts := c.fs.String("for", "", "how long, such as 30d (default 90d, at most 365d)")
	if err := c.parseWords(args, 0); err != nil {
		return err
	}
	if err := c.personAtTerminal("allow " + verb); err != nil {
		return err
	}
	var err error
	if req.Seconds, err = allowSeconds(*lasts); err != nil {
		return err
	}
	req.May = strings.Split(may, ",")
	if verb == "device" {
		return allowDevice(c, req)
	}
	if req.Computer == "" {
		if req.Computer, err = chooseComputer(c); err != nil {
			return err
		}
	}
	return allowRemote(c, req)
}

func allowSetup(c *cmd, args []string) error {
	var req localapi.AllowReq
	var machines multi
	c.fs.StringVar(&req.Room, "room", "", "the room other computers may join; this computer is its only admin")
	c.fs.BoolVar(&req.Join, "join", false, "on the computer that joins: accept one invite")
	c.fs.Var(&machines, "machine", "the full id of the other computer; with --room repeat it for several")
	c.fs.IntVar(&req.Places, "count", 0, "with --room: how many computers may join, when none is named (default 1)")
	lasts := c.fs.String("for", "", "how long, such as 1h or 3d (default 1h, at most 7d; over 1h needs --machine)")
	c.fs.StringVar(&req.Listen, "listen", daemon.DefaultListen, "with --room: the address to listen on, if networking is off")
	if err := c.parseWords(args, 0); err != nil {
		return err
	}
	req.Machines = machines
	wrong := ""
	switch {
	case req.Join == (req.Room != ""):
		wrong = "give either --room ROOM, or --join on the computer that joins"
	case req.Join && (len(machines) > 1 || req.Places != 0):
		wrong = "--join takes one --machine, and no --count"
	}
	if wrong != "" {
		return misused("allow setup", "%s", wrong)
	}
	if err := c.personAtTerminal("allow setup"); err != nil {
		return err
	}
	var err error
	if req.Seconds, err = allowSeconds(*lasts); err != nil {
		return err
	}
	return giveSetup(c, req)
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

func giveSetup(c *cmd, req localapi.AllowReq) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	st, err := cl.BriefStatus(c.ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.stderr(), "This computer's full id, for --machine on the other computer:\n  %s\n\n", st.Node)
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
		remote := func(p localapi.Permission) bool { return strings.HasPrefix(p.ID, grants.IDPrefix) }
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

// allowList shows every permission. What a person saw on the terminal is marked
// as read; what went to a file or a program is not.
func allowList(c *cmd) error {
	var r localapi.PermissionsResp
	if err := c.call("allow/list", localapi.Empty{}, &r, func(out io.Writer) {
		if len(r.Permissions) == 0 {
			fmt.Fprintln(out, "No permissions given.")
		}
		printPermissions(out, r.Permissions)
	}); err != nil || *c.json || !c.outIsTerminal() || c.personAtTerminal("allow list") != nil {
		return err
	}
	for _, p := range r.Permissions {
		if p.New {
			if err := c.cl.Call(c.ctx, "allow/dismiss", localapi.AllowDismissReq{ID: p.ID, Rev: p.Rev}, &localapi.Empty{}); err != nil {
				return err
			}
		}
	}
	return nil
}

func printPermissions(out io.Writer, ps []localapi.Permission) {
	for _, p := range ps {
		fmt.Fprintf(out, "%s  %s\n", p.ID, p.Title)
		for _, l := range p.Lines {
			fmt.Fprintln(out, "  "+l)
		}
	}
}
