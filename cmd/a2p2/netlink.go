package main

// The proxy and the inspectable link in the CLI (D80, D81): the flags of
// a2p2 net on, what the person is told before the yes, and how status
// shows them.

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/peer"
)

const netUsage = "a2p2 net on [ADDR] | net on --outbound-only [--proxy env|URL|none] [--link] [--link-only] | net off"

// proxyChoice is a proxy as the person named it: url without credentials,
// creds (user:password, escaped as in a URL) apart, noProxy, and whether
// it came from this terminal's environment.
type proxyChoice struct {
	url, creds, noProxy string
	fromEnv             bool
}

// resolveProxy reads --proxy: "" or none for no proxy, env for this
// terminal's HTTPS_PROXY and NO_PROXY (getenv), or a URL. Only http://
// proxies: an https:// or SOCKS one is refused. Errors never quote the
// value, which may hold credentials.
func resolveProxy(arg string, getenv func(string) string) (proxyChoice, error) {
	var pc proxyChoice
	raw := arg
	switch arg {
	case "", "none":
		return pc, nil
	case "env":
		raw = firstEnv(getenv, "HTTPS_PROXY", "https_proxy")
		if raw == "" {
			return pc, errors.New("HTTPS_PROXY is not set in this terminal; name the proxy: --proxy http://host:port")
		}
		pc.noProxy, pc.fromEnv = strings.TrimSpace(firstEnv(getenv, "NO_PROXY", "no_proxy")), true
	}
	raw = strings.TrimSpace(raw)
	low := strings.ToLower(raw)
	if !strings.Contains(raw, "://") {
		raw, low = "http://"+raw, "http://"+low // as HTTPS_PROXY is commonly written
	}
	if strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "socks") {
		return pc, node.CheckProxyURL(low) // refuses without quoting it
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Hostname() == "" {
		return pc, errors.New("the proxy must be http://host:port")
	}
	if u.User != nil {
		pc.creds = u.User.String()
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	pc.url = "http://" + net.JoinHostPort(u.Hostname(), port)
	if err := node.CheckProxyURL(pc.url); err != nil {
		return proxyChoice{}, err
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return proxyChoice{}, errors.New("the proxy must be http://host:port and nothing more")
	}
	// The dialer the daemon will build accepts it too.
	full := pc.url
	if pc.creds != "" {
		full = "http://" + pc.creds + "@" + net.JoinHostPort(u.Hostname(), port)
	}
	if _, err := peer.NewProxyDialer(full, pc.noProxy); err != nil {
		return proxyChoice{}, err
	}
	return pc, nil
}

func firstEnv(getenv func(string) string, names ...string) string {
	for _, n := range names {
		if v := getenv(n); v != "" {
			return v
		}
	}
	return ""
}

// netExtraText is what a person is told of the proxy and the link before
// the yes: the resolved proxy (never its credentials), and that the
// network's operator can read what goes over the link.
func netExtraText(px proxyChoice, link, linkOnly bool) []string {
	var out []string
	if px.url != "" {
		if px.fromEnv {
			out = append(out, "Read from this terminal's HTTPS_PROXY and NO_PROXY:")
		}
		out = append(out, node.EscapeDisplay(node.ProxyText(px.url, px.noProxy, px.creds != "")))
	}
	if link {
		out = append(out, node.LinkText)
	}
	if linkOnly {
		out = append(out, node.LinkOnlyText)
	}
	if px.url != "" || link {
		out = append(out, "a2p2 status shows this decision, and a network alert names it for 24 hours.")
	}
	return out
}

// decisionLines are status's lines on the proxy and the link.
func decisionLines(n localapi.Network) []string {
	var out []string
	if n.Proxy != "" {
		s := "proxy " + node.EscapeDisplay(n.Proxy)
		if n.ProxyAuth {
			s += " with credentials (kept in proxy-credentials, never shown)"
		}
		if n.NoProxy != "" {
			s += "; dialled directly: " + node.EscapeDisplay(n.NoProxy)
		}
		out = append(out, s)
	}
	switch {
	case n.LinkOnly:
		out = append(out, "link on, only: members with an HTTPS address a person gave are reached there alone, "+
			"readable by the network's operator")
	case n.Link:
		out = append(out, "link on: a member's HTTPS address a person gave is used when its direct addresses fail, "+
			"readable by the network's operator")
	default:
		out = append(out, "link off")
	}
	return out
}

// peerLinkLines are status's lines on one peer's transport, reachability
// and link URLs. Link URLs and failures can come from other machines:
// escaped.
//
// noAddr: the peer has no address to dial; dialsIn: when it last connected
// to this machine ("" for never in this run). A peer with no address that
// does connect in is outbound-only and working: its "no usable address" is
// not a failure (F10). joined: the peer was admitted recently and this
// machine has not heard from it yet: the last answer says nothing of
// failing, since a machine just admitted has not had time to answer
// (D109).
func peerLinkLines(t *localapi.Transport, links, offered []string, noAddr bool, dialsIn string, joined bool) []string {
	var out []string
	if t != nil {
		s := "transport " + t.Transport
		if t.FallbackSince != "" {
			s += " since " + clock(t.FallbackSince)
		}
		out = append(out, s)
		r := "last verified answer: never in this run"
		if t.Verified != "" {
			r = "last verified answer " + clock(t.Verified) + " over " + node.EscapeDisplay(t.VerifiedVia)
		}
		switch {
		case t.Failure != "" && noAddr && strings.Contains(t.Failure, "no usable address") && dialsIn != "":
			r += "; outbound-only: it dials us (last " + dialsIn + ")"
		case t.Failure != "" && !joined:
			r += "; failing since " + clock(t.FailedAt) + ": " + node.EscapeDisplay(t.Failure)
		}
		out = append(out, r)
	}
	if len(links) > 0 {
		out = append(out, "link URLs (given by a person): "+escapeAll(links, ", "))
	}
	for _, o := range offered {
		out = append(out, "link URL offered by a member, not dialled: "+node.EscapeDisplay(o)+
			"; add it to link_peers in config.json to use it")
	}
	return out
}

// peerNotAnswering reports whether a peer is failing or has gone so long
// without answering that status should say so and point at a2p2 net check.
// A failure of the last attempt is one sign; being unheard for
// node.QuietAfter is another (an hour means asleep, offline or unreachable,
// D96). An outbound-only peer that dials in is working, not failing (F10).
func peerNotAnswering(t *localapi.Transport, lastHeard string, noAddr bool, dialsIn string) bool {
	if t != nil && t.Failure != "" {
		if noAddr && strings.Contains(t.Failure, "no usable address") && dialsIn != "" {
			return false // F10: it has nothing to dial but it dials us
		}
		return true
	}
	if lastHeard != "" {
		if at, err := time.Parse(time.RFC3339, lastHeard); err == nil && time.Since(at) > node.QuietAfter {
			return true
		}
	}
	return false
}

// notAnsweringSince is when a peer stopped answering: when its last attempt
// failed, or, with no failure recorded, when it was last heard.
func notAnsweringSince(t *localapi.Transport, lastHeard string) string {
	if t != nil && t.Failure != "" && t.FailedAt != "" {
		return t.FailedAt
	}
	return lastHeard
}

// recentlyJoined reports whether a machine this machine has not heard
// from joined within node.RecentlyAdmittedFor: status says it joined and
// has not been heard from yet, and leaves out the transport lines that say
// failing (D109). A stamp that does not parse is not a recent joining.
func recentlyJoined(joined string) bool {
	at, err := time.Parse(time.RFC3339, joined)
	return err == nil && time.Since(at) < node.RecentlyAdmittedFor
}

// joinLinks names the link URLs of the invite in token, if any, and asks
// the person at this terminal whether they may be used; true only after
// a yes, and only under a networking decision with --link (otherwise the
// daemon would not dial them, and the person is told so). Nothing is
// dialled before.
func joinLinks(c *cmd, cl *localapi.Client, token string) bool {
	tok, err := core.DecodeToken(token)
	if err != nil || len(tok.Links) == 0 {
		return false // the daemon reports a bad token
	}
	// From another person's invite: escaped.
	urls := escapeAll(tok.Links, ", ")
	var st localapi.Status
	if cl.Call(c.ctx, "status", localapi.StatusReq{}, &st) != nil || !st.Network.Link {
		fmt.Fprintln(os.Stderr, "This invite also names HTTPS addresses of the admin machine: "+urls+
			". They are not used: this machine's networking decision does not include --link.")
		return false
	}
	if !terminal() {
		return false
	}
	how := "if every direct address of the admin machine fails"
	if st.Network.LinkOnly {
		how = "instead of its direct addresses (--link-only)"
	}
	fmt.Fprintln(os.Stderr, "This invite also names HTTPS addresses of the admin machine: "+urls+". a2p2 would connect "+
		"there "+how+", now and later, to join and then to fetch the room. What goes over them is readable by the "+
		"network's operator, or the platform in front of that machine: room text, membership, keys and addresses.")
	return askYes("Use these HTTPS addresses? Type yes: ")
}

// connectsInAgo is a member's latest connection to this machine as the
// words peerLinkLines takes, "" when none.
func connectsInAgo(c *node.ConnectIn) string {
	if c == nil {
		return ""
	}
	return inAgo(c.AgoS)
}
