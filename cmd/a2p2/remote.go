package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func allowRemote(c *cmd, req localapi.AllowRemoteReq) error {
	cl, err := c.client()
	if err != nil {
		return err
	}
	var o localapi.AllowOfferResp
	if err := cl.Call(c.ctx, "allow/remote/offer", req, &o); err != nil {
		return err
	}
	fmt.Fprintln(c.stderr(), o.Text)
	if !c.askYes("Allow this? Type yes: ") {
		return errors.New("nothing allowed")
	}
	req.Expires, req.Text = o.Expires, o.Text
	var p localapi.Permission
	return c.call("allow/remote", req, &p, func(out io.Writer) {
		fmt.Fprintf(out, "Given (%s): %s.\na2p2 remote log shows what it did; a2p2 allow stop %[1]s ends it.\n", p.ID, p.Title)
	})
}

// noOtherComputer is what to do when there is none to allow.
const noOtherComputer = "no other computer shares a room with this one. Connect one first: a2p2 invite ROOM here, a2p2 join there"

// chooseComputer lists the computers that share a room with this one and
// returns the full id of the one whose number the person types. A name is
// never enough to choose by: a computer picks its own.
func chooseComputer(c *cmd) (string, error) {
	cl, err := c.client()
	if err != nil {
		return "", err
	}
	self, err := cl.BriefStatus(c.ctx)
	if err != nil {
		return "", err
	}
	var rooms localapi.RoomsResp
	if err := cl.Call(c.ctx, "room/list", localapi.RoomListReq{}, &rooms); err != nil {
		return "", err
	}
	names := map[string]string{}
	for _, r := range rooms.Rooms {
		for _, m := range r.Members {
			if m.Node != self.Node {
				names[m.Node] = cmp.Or(names[m.Node], m.Name)
			}
		}
	}
	if len(names) == 0 {
		return "", refusal(node.ErrorNotFound, "%s", noOtherComputer)
	}
	if *c.json {
		return "", usagef("--json asks no questions: name the computer with --computer ID, as a2p2 status --fingerprint there shows it")
	}
	var given localapi.PermissionsResp
	if err := cl.Call(c.ctx, "allow/list", localapi.Empty{}, &given); err != nil {
		return "", err
	}
	ids := slices.Sorted(maps.Keys(names))
	w := c.stderr()
	fmt.Fprintln(w, "Computers that share a room with this one:")
	for i, id := range ids {
		// The mark stands on the line of the id, where no name can fake it.
		mark := ""
		if slices.ContainsFunc(given.Permissions, func(p localapi.Permission) bool {
			return p.Open && p.Computer == id
		}) {
			mark = "  allowed already"
		}
		name := display.Isolate(display.EscapeDisplay(cmp.Or(names[id], "(no name)")))
		fmt.Fprintf(w, "  %d  %s\n     %s%s\n", i+1, name, id, mark)
	}
	fmt.Fprintln(w, "A computer picks its own name; a2p2 status --fingerprint there shows its id.")
	n, err := strconv.Atoi(strings.TrimSpace(c.ask("Allow which one? Type its number, or Enter for none: ")))
	if err != nil || n < 1 || n > len(ids) {
		return "", errors.New("nothing allowed")
	}
	return ids[n-1], nil
}

func remoteLog(c *cmd) error {
	var r localapi.RemoteLogResp
	return c.call("remote/log", localapi.Empty{}, &r, func(out io.Writer) { printRemoteLog(out, r) })
}

// printRemoteLog takes computer and about as they are: the daemon escaped them.
func printRemoteLog(out io.Writer, r localapi.RemoteLogResp) {
	if len(r.Lines) == 0 {
		fmt.Fprintln(out, "No other computer or device has asked for anything here.")
	}
	for _, l := range r.Lines {
		about := l.About
		if about != "" {
			about = "  " + about
		}
		fmt.Fprintf(out, "%s  %s  %s%s  %s\n", clock(l.At), l.Computer, display.EscapeDisplay(l.Op), about, display.EscapeDisplay(l.Result))
	}
}
