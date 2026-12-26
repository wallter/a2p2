package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/peer"
	"github.com/wallter/a2p2/internal/wire"
)

type addrCheckOut struct {
	Invite bool             `json:"invite,omitempty"`
	Addrs  []wire.AddrCheck `json:"addrs"`
	Advice string           `json:"advice"`
}

func netCheck(c *cmd, args []string) error {
	invite := c.fs.Bool("invite", false, "check the addresses and key of an invite (token as argument or on stdin)")
	c.sub = "net check"
	if err := c.fs.Parse(permute(c.fs, args)); err != nil {
		return errUsage
	}
	rest := c.fs.Args()
	switch {
	case *invite:
		if len(rest) > 1 {
			return usagef("a2p2 net check --invite [TOKEN]")
		}
		token := ""
		if len(rest) == 1 && rest[0] != "-" {
			token = rest[0]
		} else if c.isTerminal() {
			token = c.ask("Paste the full invite starting with a2p2: ")
		} else {
			in := c.stdin()
			b, err := interruptible(c, nothingChanged, func() ([]byte, error) { return io.ReadAll(io.LimitReader(in, 4096)) })
			if err != nil {
				return err
			}
			token = strings.TrimSpace(string(b))
		}
		tok, err := core.DecodeToken(token)
		if err != nil {
			return usagef("%v", err)
		}
		want := func(n string) error {
			if fp, ok := core.KeyFingerprint(n); !ok || fp != tok.Fingerprint {
				return errors.New("not the invite's key")
			}
			return nil
		}
		_, err = addrCheck(c, tok.Addrs, want, true)
		return err
	case len(rest) == 1:
		out, err := addrCheck(c, rest, nil, false)
		if err != nil {
			return err
		}

		if len(out.Addrs) == 0 || out.Addrs[0].Result != wire.ProbeReached {
			return fmt.Errorf("%s did not answer as an a2p2 machine", display.EscapeDisplay(rest[0]))
		}
		return nil
	case len(rest) > 1:
		return usagef("a2p2 net check [HOST:PORT | --invite [TOKEN]]")
	}
	var nc node.NetCheck
	return c.call("net/check", nil, &nc, func(out io.Writer) { printNetCheck(out, nc) })
}

func addrCheck(c *cmd, addrs []string, want func(string) error, invite bool) (addrCheckOut, error) {
	out := addrCheckOut{Invite: invite}
	p, err := peer.NewThrowawayProber()
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
	defer cancel()
	for _, a := range addrs {
		out.Addrs = append(out.Addrs, p.ProbeWith(ctx, a, want))
	}
	out.Advice = addrAdvice(out)
	if *c.json {
		return out, writeJSON(c.stdout(), out)
	}
	reply := replyOutput{w: c.stdout()}
	for _, r := range out.Addrs {
		fmt.Fprintln(&reply, addrLine(r))
		if r.Node != "" {
			fmt.Fprintln(&reply, "    key", display.EscapeDisplay(node.Fingerprint(r.Node)))
		}
	}
	fmt.Fprintln(&reply, out.Advice)
	return out, reply.err
}

func addrLine(r wire.AddrCheck) string {
	what := map[string]string{
		wire.ProbeReached:     "an a2p2 machine answered",
		wire.ProbeRefused:     "refused",
		wire.ProbeTimeout:     "timed out",
		wire.ProbeWrongKey:    "certificate key mismatch",
		wire.ProbeNotA2P2:     "not an a2p2 machine",
		wire.ProbeIntercepted: "intercepted",
		wire.ProbeUnreachable: "unreachable",
		wire.ProbeNotTried:    "not tried",
	}[r.Result]
	if what == "" {
		what = display.EscapeDisplay(r.Result)
	}
	s := fmt.Sprintf("  %-28s %s", display.EscapeDisplay(r.Addr), what)
	if r.Result != wire.ProbeNotTried {
		s += fmt.Sprintf(" in %d ms", r.MS)
	}
	if r.Detail != "" && r.Result != wire.ProbeReached {
		s += ": " + display.EscapeDisplay(r.Detail)
	}
	return s
}

func addrAdvice(out addrCheckOut) string {
	best := ""
	addr := ""
	var top wire.AddrCheck
	rank := map[string]int{wire.ProbeReached: 8, wire.ProbeWrongKey: 7, wire.ProbeIntercepted: 5,
		wire.ProbeNotA2P2: 4, wire.ProbeRefused: 3,
		wire.ProbeTimeout: 2, wire.ProbeUnreachable: 1}
	for _, r := range out.Addrs {
		if best == "" || rank[r.Result] > rank[best] {
			best, addr, top = r.Result, display.EscapeDisplay(r.Addr), r
		}
	}
	switch best {
	case wire.ProbeReached:
		if out.Invite {
			return "The invite's admin machine answers at " + addr + " with the key the invite names; the check " +
				"stopped after the TLS handshake (a throwaway certificate, no request), and the invite is unused."
		}
		return "An a2p2 machine answers at " + addr + "; compare the key above with the one its person reads to you."
	case wire.ProbeWrongKey:
		return "The certificate offered at " + addr + " names another key than this invite's: do not use the " +
			"invite there; ask its person for a new one."
	case wire.ProbeNotA2P2:
		return "Something answers at " + addr + ", but it is not an a2p2 machine: check the port."
	case wire.ProbeIntercepted:
		return node.InterceptedAdvice(addr, top.Issuer, out.Invite, false)
	case wire.ProbeRefused:
		if out.Invite {
			return "Nothing listens at " + addr + ": on the computer that invited, run a2p2 net on, then join again. " +
				"If it was on already, a2p2 status there shows its address; if that differs, make a new invite."
		}
		return "Nothing listens at " + addr + ": the other machine may have networking off or listen on another port."
	case wire.ProbeTimeout:
		if out.Invite {
			return "No answer from " + addr + ": the computer that invited must accept connections from this one " +
				"(same network or VPN, that TCP port open, machine on). If it cannot, invite from the other computer, " +
				"or see docs/INSTALL.md, \"Reaching a machine\"."
		}
		return "No answer from " + addr + ": a firewall or router drops the connection, or the machine is off; " +
			"if it cannot accept connections, it can still take part by connecting out."
	}
	if best == wire.ProbeUnreachable && top.OnLink {
		return node.OnLinkAdviceFor(runtime.GOOS)
	}
	return "The address cannot be reached from this network; check the address and this machine's connection."
}

func inAgo(s int64) string {
	if s < 60 {
		return fmt.Sprintf("%d s ago", s)
	}
	return fmt.Sprintf("%d min ago", s/60)
}

func printNetCheck(out io.Writer, nc node.NetCheck) {
	esc := display.EscapeDisplay
	switch {
	case nc.State == node.NetworkOn && nc.Listening:
		fmt.Fprintf(out, "network    on, listening on %s\n", addressText(nc.Listen))
	case nc.State == node.NetworkOn:
		fmt.Fprintf(out, "network    on, but not listening: %s\n", esc(strings.TrimPrefix(nc.Fault, "not listening: ")))
	case nc.State == node.NetworkOutbound:
		fmt.Fprintln(out, "network    outbound only, listening on nothing; invite and approve joins from an admin that listens")
	default:
		fmt.Fprintln(out, "network    off: nothing was tried")
	}
	if nc.IPv4Only {
		fmt.Fprintln(out, "           IPv4 only: this decision was recorded before a2p2 listened on IPv6; run a2p2 net on "+
			"again to add it")
	}
	if len(nc.Advertised) > 0 {
		fmt.Fprintln(out, "advertised", escapeAll(nc.Advertised, ", "))
	}
	if nc.State != node.NetworkOff {
		fmt.Fprintln(out, "members")
		if len(nc.Members) == 0 {
			fmt.Fprintln(out, "  none: no other machine is in this machine's rooms")
		}
		told := map[string]bool{}
		for _, m := range nc.Members {
			who := short(m.Node)
			if m.Name != "" {
				who = esc(m.Name) + " (" + who + ")"
			}
			fmt.Fprintf(out, "  %s / %s\n", esc(m.RoomLabel), who)
			switch {
			case len(m.Addrs) == 0 && m.ConnectsIn != nil:
				fmt.Fprintln(out, "    connects in (last "+inAgo(m.ConnectsIn.AgoS)+")")
			case len(m.Addrs) == 0:
				fmt.Fprintln(out, "    no address known: it has not said where it listens (it may connect out only)")
			case m.ConnectsIn != nil:
				fmt.Fprintln(out, "    also connects in (last "+inAgo(m.ConnectsIn.AgoS)+")")
			}
			for _, a := range m.Addrs {
				fmt.Fprintln(out, "  "+addrLine(a))
			}
			if m.NoAnswer != nil && !told[m.Node] {
				told[m.Node] = true
				fmt.Fprintln(out, "    "+m.NoAnswer.Text)
			}
		}
	}
	line := "reachable by peers: " + esc(nc.Reach.State)
	if nc.Reach.Checked != "" {
		line += ", checked " + clock(nc.Reach.Checked)
	}
	if len(nc.Reach.Reached) > 0 {
		line += " at " + escapeAll(nc.Reach.Reached, ", ")
	}
	if nc.Reach.Why != "" {
		line += " (" + esc(nc.Reach.Why) + ")"
	}
	fmt.Fprintln(out, line)
	if len(nc.Reach.NotTried) > 0 {
		fmt.Fprintln(out, "not tried by members:", escapeAll(nc.Reach.NotTried, ", "), "("+node.NotTriedText+")")
	}
	for _, n := range nc.Reach.NotChecked {
		if len(nc.Reach.ConnectedIn) > 0 {
			n = "dial-back " + n
		}
		fmt.Fprintln(out, esc(n))
	}
	for _, a := range nc.NotAdvertised {
		fmt.Fprintln(out, "not advertised:", esc(a))
	}
	if len(nc.Reach.Saw) > 0 {
		fmt.Fprintln(out, "members see this machine as", escapeAll(nc.Reach.Saw, ", "), "(what they say; shown, never advertised)")
	}
	if nc.Forward != "" {
		fmt.Fprintln(out, "if the router forwards the port by hand, config.json needs:", esc(nc.Forward))
	}

	fmt.Fprintln(out, esc(nc.Advice))
}
