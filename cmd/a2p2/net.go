package main

// a2p2 net on and off: the networking decision asked at a terminal, its result, and the network lines status and doctor show, of addresses and of held ones.

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// Label loopback addresses without implying that a public or LAN address
// was tested from another machine. The address is escaped: an advertised
// one can be the router's answer.
func addressText(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err == nil && (net.ParseIP(host).IsLoopback() || strings.EqualFold(host, "localhost")) {
		return node.EscapeDisplay(addr) + " (this machine only)"
	}
	return node.EscapeDisplay(addr)
}

// printNetwork prints the network lines of status; net on prints just
// these after a decision.
func printNetwork(w io.Writer, st localapi.Status) {
	switch {
	case st.Network.Reason == "being applied":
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
			// it can quote members' dial-back errors
			reach += " (" + node.EscapeDisplay(st.Reach.Why) + ")"
		}
		fmt.Fprintln(w, "         "+reach+"; a2p2 net check explains")
	}
}

// advertisedWarning is said before a2p2 net on: who learns the addresses
// it advertises. a2p2 status lists them once it listens.
const advertisedWarning = "Every member of your rooms and every holder of an invite gets the addresses it advertises, " +
	"which can include VPN and office network addresses. a2p2 status lists them once it listens."

// netCmd is a person's networking decision: shown exactly, asked at a
// terminal, recorded by the daemon (a decided request of kind network),
// and applied by the daemon at once.
func netCmd(c *cmd, args []string) error {
	if len(args) > 0 && args[0] == "check" {
		return netCheck(c, args[1:]) // observes only: no decision, no terminal needed
	}
	outbound := c.fs.Bool("outbound-only", false, "connect out only; listen on nothing")
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	rest := c.fs.Args()
	if len(rest) == 0 || (rest[0] != "on" && rest[0] != "off") || len(rest) > 2 ||
		rest[0] == "off" && (len(rest) > 1 || *outbound) || *outbound && len(rest) > 1 {
		return usagef("a2p2 net on [ADDR] | net on --outbound-only | net off")
	}
	if rest[0] == "on" && asAgent() {
		req := localapi.AllowNetReq{By: c.agentName()}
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
	if !terminal() {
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
		fmt.Fprintln(os.Stderr, "This machine will connect out to room members and to admins when joining a room. It will accept no incoming connections.")
	default:
		fmt.Fprintln(os.Stderr, "This machine will stop listening for connections and connecting to other machines.")
	}
	fmt.Fprintln(os.Stderr, "The daemon applies it as soon as it is recorded.")
	if !askYes("Apply this? Type yes: ") {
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

// netApplied waits until the daemon applies the decision res, and shows it.
func netApplied(c *cmd, cl *localapi.Client, res localapi.NetResp) error {
	fmt.Fprintf(os.Stderr, "recorded as decision %s\n", res.Request)
	st, err := netWait(c, cl, res)
	if err != nil {
		return err
	}
	if *c.json {
		return status(c)
	}
	var out replyOutput
	printNetwork(&out, st) // the decision's result, not the whole status
	if err := notApplied(st.Network); err != nil {
		return err
	}
	return out.err
}

// notApplied is the error of a decision the daemon could not carry out,
// such as listening on a port another program holds; nil when it runs as
// decided or is still being applied.
func notApplied(n localapi.Network) error {
	if n.Applied == "" || n.Reason == "being applied" {
		return nil
	}
	return fmt.Errorf("the decision is recorded, but this machine is %s: %s. If another program uses that port, choose another: a2p2 net on HOST:PORT",
		n.Applied, node.EscapeDisplay(n.Reason))
}

// heldText says, for status and doctor, how many of a machine's addresses
// are kept and not dialled, and why (D71); "" when none. Every string is
// another machine's or the store's, so each is escaped for the terminal.
func heldText(held []node.HeldAddr) string {
	if len(held) == 0 {
		return ""
	}
	parts := make([]string, 0, len(held))
	for _, h := range held {
		parts = append(parts, node.EscapeDisplay(h.Addr)+" ("+node.EscapeDisplay(h.Why)+")")
	}
	n := "1 address is"
	if len(held) > 1 {
		n = fmt.Sprintf("%d addresses are", len(held))
	}
	return n + " held and not dialled, on another machine's word: " + strings.Join(parts, ", ") +
		"; " + heldFix
}

// heldFix is what a person does about a held address they want dialled:
// an invite this machine's person accepts is the only way an address the
// rule refuses is dialled (D71), and a member may join again.
const heldFix = "to have this machine dial one, ask that machine's person for an invite and run a2p2 join with it"
