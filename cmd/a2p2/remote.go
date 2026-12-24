package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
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

// remoteCmd shows what other computers did here.
func remoteCmd(c *cmd, args []string) error {
	if err := c.fs.Parse(permute(c.fs, args)); err != nil || c.fs.NArg() != 1 || c.fs.Arg(0) != "log" {
		return usagef("a2p2 remote log")
	}
	var r localapi.RemoteLogResp
	return c.call("remote/log", localapi.Empty{}, &r, func(out io.Writer) {
		if len(r.Lines) == 0 {
			fmt.Fprintln(out, "No other computer has asked for anything here.")
		}
		for _, l := range r.Lines {
			about := l.About
			if about != "" {
				about = "  " + about
			}
			fmt.Fprintf(out, "%s  %s  %s%s  %s\n", clock(l.At), l.Computer, display.EscapeDisplay(l.Op), about, l.Result)
		}
	})
}
