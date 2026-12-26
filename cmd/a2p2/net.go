package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

func addressText(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err == nil && (net.ParseIP(host).IsLoopback() || strings.EqualFold(host, "localhost")) {
		return display.EscapeDisplay(addr) + " (this machine only)"
	}
	return display.EscapeDisplay(addr)
}

func printNetwork(w io.Writer, st localapi.Status) {
	switch {
	case st.Network.Reason == localapi.BeingApplied:
		fmt.Fprintf(w, "network  %s decided, being applied (still %s)\n", st.Network.State, st.Network.Applied)
	case st.Network.Applied != "":
		fmt.Fprintf(w, "network  %s, %s\n", st.Network.State, st.Network.Reason)
	case st.Network.State == "on":
		fmt.Fprintf(w, "network  on, listening on %s\n", addressText(st.Network.Listen))
		if st.Network.IPv4Only {
			fmt.Fprintln(w, "         IPv4 only: decided before a2p2 listened on IPv6; run a2p2 net on again to add it")
		}
		if len(st.Listen) > 0 {
			addresses := make([]string, 0, len(st.Listen))
			for _, addr := range st.Listen {
				addresses = append(addresses, addressText(addr))
			}
			fmt.Fprintln(w, "         advertised:", strings.Join(addresses, ", "))
		}
	case st.Network.State == "outbound":
		fmt.Fprintln(w, "network  outbound only, accepts no incoming connections; invite and approve joins from an admin that listens")
	default:
		fmt.Fprintln(w, "network  off, this machine only. To connect to other machines, run a2p2 net on.")
	}
	if st.Network.State != "off" {
		reach := "reachable by peers: " + st.Reach.State
		if st.Reach.Checked != "" {
			reach += ", checked " + clock(st.Reach.Checked)
		}
		if st.Reach.Why != "" {

			reach += " (" + display.EscapeDisplay(st.Reach.Why) + ")"
		}
		fmt.Fprintln(w, "         "+reach+"; a2p2 net check explains")
	}
}

const advertisedWarning = "Every member of your rooms and every holder of an invite gets the addresses it advertises, " +
	"which can include VPN and office network addresses. a2p2 status lists them once it listens."

func netCmd(c *cmd, args []string) error {
	if len(args) > 0 && args[0] == "check" {
		return netCheck(c, args[1:])
	}
	outbound := c.fs.Bool("outbound-only", false, "connect out only; listen on nothing")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	rest := c.fs.Args()
	if len(rest) == 0 || (rest[0] != "on" && rest[0] != "off") || len(rest) > 2 ||
		rest[0] == "off" && (len(rest) > 1 || *outbound) || *outbound && len(rest) > 1 {
		what := "a2p2 net needs on or off"
		if len(rest) > 0 && (rest[0] == "on" || rest[0] == "off") {
			what = "a2p2 net " + rest[0] + " does not take these arguments together"
		}
		return misused("net", "%s", what)
	}
	if rest[0] == "on" && len(rest) == 2 {
		// Checked before anybody is asked to say yes.
		if err := node.CheckListen(rest[1]); err != nil {
			return refusal(node.ErrorInvalid, "%v", err)
		}
	}
	if rest[0] == "on" && c.asAgent() {
		by, err := c.agentName()
		if err != nil {
			return err
		}
		req := localapi.AllowNetReq{By: by}
		if *outbound {
			req.State = node.NetworkOutbound
		} else if len(rest) == 2 {
			req.State, req.Listen = node.NetworkOn, rest[1]
		}
		cl, err := c.client()
		if err != nil {
			return err
		}
		var res localapi.NetResp
		if err := cl.Call(c.ctx, "allow/net", req, &res); !notAllowed(err) {
			if err != nil {
				return err
			}
			return netApplied(c, cl, res)
		}
	}
	if c.asAgent() {
		words := append([]string{"a2p2", "net"}, rest...)
		if *outbound {
			words = append(words, "--outbound-only")
		}
		return personNeeded(words...)
	}
	if err := daemon.CheckHome(c.home); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	req := localapi.NetReq{State: "off"}
	switch {
	case rest[0] == "on" && *outbound:
		req.State = "outbound"
	case rest[0] == "on":
		req.State = "on"
		req.Listen = daemon.DefaultListen
		if len(rest) == 2 {
			req.Listen = rest[1]
		}
	}
	switch req.State {
	case "on":
		if err := netTerms(c, req.Listen); err != nil {
			return err
		}
	case "outbound":
		fmt.Fprintln(c.stderr(), "This machine will connect out to room members and to admins when joining a room. It will accept no incoming connections.")
	default:
		fmt.Fprintln(c.stderr(), "This machine will stop listening for connections and connecting to other machines.")
	}
	fmt.Fprintln(c.stderr(), "The daemon applies it as soon as it is recorded.")
	if !c.askYes("Apply this? Type yes: ") {
		return errors.New("nothing changed")
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	var res localapi.NetResp
	if err := cl.Call(c.ctx, "net", req, &res); err != nil {
		return err
	}
	return netApplied(c, cl, res)
}

func netApplied(c *cmd, cl *localapi.Client, res localapi.NetResp) error {
	fmt.Fprintf(c.stderr(), "recorded as decision %s\n", res.Request)
	st, err := netWait(c, cl, res)
	if err != nil {
		return err
	}
	if res.State == node.NetworkOff && st.Door != nil {
		fmt.Fprintf(c.stderr(), "Phones can still use this computer at %s; a2p2 remote door off closes that.\n", st.Door.Origin)
	}
	if *c.json {
		return status(c, true)
	}
	out := replyOutput{w: c.stdout()}
	printNetwork(&out, st)
	if err := notApplied(st.Network); err != nil {
		return err
	}
	return out.err
}

func notApplied(n localapi.Network) error {
	if n.Applied == "" || n.Reason == "being applied" {
		return nil
	}
	return fmt.Errorf("the decision is recorded, but this machine is %s: %s. If another program uses that port, choose another: a2p2 net on HOST:PORT",
		n.Applied, display.EscapeDisplay(n.Reason))
}

func heldText(held []addrbook.HeldAddr) string {
	if len(held) == 0 {
		return ""
	}
	parts := make([]string, 0, len(held))
	for _, h := range held {
		parts = append(parts, display.EscapeDisplay(h.Addr)+" ("+display.EscapeDisplay(h.Why)+")")
	}
	n := "1 address is"
	if len(held) > 1 {
		n = fmt.Sprintf("%d addresses are", len(held))
	}
	return n + " held and not dialled, on another machine's word: " + strings.Join(parts, ", ") +
		"; " + heldFix
}

const heldFix = "to have this machine dial one, ask that machine's person for an invite and run a2p2 join with it"
