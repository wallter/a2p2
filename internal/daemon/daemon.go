// Package daemon assembles a machine: home directory, key, database, the
// next version's path (records, room log, pull, join), local API, peer
// listener and web UI. It also knows how to find or start the daemon from
// another process.
package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/peer"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/web"
)

// Config is home/config.json. Everything is optional.
type Config struct {
	Name      string   `json:"name,omitempty"`      // machine name shown to peers; default: hostname
	Advertise []string `json:"advertise,omitempty"` // addresses to give peers instead of detected ones
	UI        string   `json:"ui,omitempty"`        // web UI address; default 127.0.0.1:7422
	// LinkAdvertise is this machine's own link URL (https://host[:port][/prefix],
	// PROTOCOL 5.1), given to peers in the addrs of its pulls and in its
	// invites while networking is on. Nothing here serves it yet: the link
	// listener is separate (link_listen).
	LinkAdvertise string `json:"link_advertise,omitempty"`
	// LinkPeers are link URLs a person gives for peers, node id to URL:
	// the only link URLs this machine may dial besides those of invites it
	// accepted. A URL another member lists is held, never dialled.
	LinkPeers map[string]string `json:"link_peers,omitempty"`
	// LinkListen is the inspectable link's listener (PROTOCOL 11), plain
	// HTTP/1.1, e.g. "127.0.0.1:8080" behind an ingress or a local TLS
	// proxy; absent: none. It runs only while networking is on.
	LinkListen string `json:"link_listen,omitempty"`
	// LinkListenPublic allows a link_listen address that is not loopback:
	// room text then crosses that network in plain HTTP, and status warns.
	LinkListenPublic bool `json:"link_listen_public,omitempty"`
	// Introducer is "<node id>@host:port": the machine a2p2 join CODE
	// resolves short codes at (DESIGN 7), usually an always-on member.
	// Its node id is pinned from here, so the joiner never dials an
	// unpinned machine with a code. Absent: codes need CODE@host of a
	// machine this one already knows.
	Introducer string `json:"introducer,omitempty"`
}

// ParseIntroducer splits config.json's introducer, "<node id>@host:port",
// into the node id and its address; the reason it gives never holds a
// value from the file.
func ParseIntroducer(s string) (nodeID, addr string, err error) {
	const want = "introducer must be \"<node id>@host:port\": the full node id of the machine (a2p2 status on it), then its address"
	id, a, ok := strings.Cut(strings.TrimSpace(s), "@")
	if !ok || !core.ValidNode(id) {
		return "", "", fmt.Errorf("%s; the node id is not one (fix \"introducer\" in config.json)", want)
	}
	if !core.ValidAddr(a) {
		return "", "", fmt.Errorf("%s; the address is not host:port (fix \"introducer\" in config.json)", want)
	}
	return id, a, nil
}

const (
	DefaultUI     = "127.0.0.1:7422"
	DefaultListen = "0.0.0.0:7423"
)

// Home returns the state directory: $A2P2_HOME or ~/.a2p2.
func Home() string {
	if h := os.Getenv("A2P2_HOME"); h != "" {
		return h
	}
	d, err := os.UserHomeDir()
	if err != nil {
		return ".a2p2"
	}
	return filepath.Join(d, ".a2p2")
}

// PrepareHome creates the state directory if needed and refuses to use one
// that other users could read or that belongs to someone else: the socket in
// it grants full control of the node.
func PrepareHome(home string) error {
	if err := makeHome(home); err != nil {
		return err
	}
	return CheckHome(home)
}

// CheckHome verifies an existing state directory without creating anything.
// Clients call it before dialing the socket inside: a socket in a directory
// someone else controls could be an impostor that reads what we send it.
// The directories above it are checked too, since a user who can change one
// could put another directory at the home's path later, while a client
// that checked once keeps dialing the path.
func CheckHome(home string) error {
	fi, err := os.Lstat(home)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory (symlinks are not followed)", home)
	}
	if err := checkPrivate(fi, home); err != nil { // sys_unix.go, sys_windows.go
		return err
	}
	_, err = checkAncestors(home)
	return err
}

// HomeWarnings are what CheckHome accepts but a person should know: a
// directory above the home that a group this user is in can change, so
// that anyone else in the group could replace the home. Status and doctor
// print them and the daemon logs them at start. None when CheckHome fails.
func HomeWarnings(home string) []string {
	if CheckHome(home) != nil {
		return nil
	}
	w, _ := checkAncestors(home)
	return w
}

// LoadConfig reads home/config.json; a missing file is the empty Config.
func LoadConfig(home string) (Config, error) {
	c, _, err := loadConfig(home)
	return c, err
}

// retiredKeys are config.json keys earlier versions read, with what to do
// instead (D92).
var retiredKeys = map[string]string{
	"listen": "\"listen\" in config.json is no longer read: give the address to a2p2 net on ADDR " +
		"(without one, " + DefaultListen + ")",
}

// loadConfig is LoadConfig with a warning for each key it does not read:
// a retired one with what to do instead, an unknown one as ignored.
func loadConfig(home string) (Config, []string, error) {
	var c Config
	b, err := os.ReadFile(filepath.Join(home, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil, nil
	}
	if err != nil {
		return c, nil, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, nil, fmt.Errorf("config.json: %w", err)
	}
	var keys map[string]json.RawMessage
	_ = json.Unmarshal(b, &keys) // it parsed as an object above
	// Keys compare as encoding/json matches them: without case.
	known := map[string]bool{}
	for _, f := range reflect.VisibleFields(reflect.TypeFor[Config]()) {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		known[strings.ToLower(name)] = true
	}
	var warn []string
	for k := range keys {
		switch low := strings.ToLower(k); {
		case known[low]:
		case retiredKeys[low] != "":
			warn = append(warn, retiredKeys[low])
		default:
			warn = append(warn, "config.json holds "+strconv.Quote(k)+", which a2p2 does not read; it is ignored")
		}
	}
	slices.Sort(warn)
	return c, warn, nil
}

// uiReadTimeout bounds how long the page's server waits for a whole
// request, body included, so that a local program cannot hold its
// connections open by sending a body slowly. A variable for tests.
var uiReadTimeout = 30 * time.Second

func sockPath(home string) string { return filepath.Join(home, "sock") }

// newToken returns a fresh random key (the local key, localkey.go). It is
// never reused across starts.
func newToken() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// advertised works out which addresses other nodes should dial; IPv4
// only for a decision recorded before IPv6 (DESIGN 11). An "advertise"
// entry the listener cannot serve (an IPv6 address under an IPv4-only
// decision or listener, an IPv4 one on an IPv6 listener) is left out and
// returned in dropped, with why.
func advertised(cfg Config, ln net.Listener, ipv4Only bool) (addrs, dropped []string) {
	if ln == nil {
		return nil, nil
	}
	tcp := ln.Addr().(*net.TCPAddr)
	if len(cfg.Advertise) > 0 {
		ip, _ := netip.AddrFromSlice(tcp.IP)
		ip = ip.Unmap()
		v4, v6 := !ip.IsUnspecified() && ip.Is4() || ipv4Only, !ip.IsUnspecified() && ip.Is6()
		for _, a := range cfg.Advertise {
			ap, err := netip.ParseAddrPort(a)
			switch {
			case err == nil && v4 && ap.Addr().Unmap().Is6() && !ap.Addr().Is4In6():
				dropped = append(dropped, a+" (an IPv6 address; the listener takes IPv4 only)")
			case err == nil && v6 && ap.Addr().Unmap().Is4():
				dropped = append(dropped, a+" (an IPv4 address; the listener takes IPv6 only)")
			default:
				addrs = append(addrs, a)
			}
		}
		return addrs, dropped
	}
	port := fmt.Sprint(tcp.Port)
	if tcp.IP.IsLoopback() {
		return []string{net.JoinHostPort(tcp.IP.String(), port)}, nil
	}
	if !tcp.IP.IsUnspecified() {
		return []string{net.JoinHostPort(tcp.IP.String(), port)}, nil
	}
	// Unspecified: one dual-stack socket; IPv4 and global IPv6 addresses
	// (DESIGN 11).
	return advertisable(localAddrs(), tcp.Port, ipv4Only), nil
}

// checkLinkAdvertise says why u cannot be advertised as this machine's link
// URL; the reason never holds the URL.
func checkLinkAdvertise(u string) error {
	_, err := core.ParseLinkURL(u)
	return err
}

// checkLinkListen says why addr cannot be the link listener's address:
// not host:port, or not loopback without link_listen_public.
func checkLinkListen(addr string, public bool) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return errors.New("not host:port")
	}
	if public || linkLoopback(host) {
		return nil
	}
	return errors.New("not a loopback address, and link_listen_public is not true")
}

// linkLoopback says whether host is a loopback address or localhost.
func linkLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

// ConfigWarnings are what status prints and the daemon logs about
// config.json: each key it does not read (a retired one says what to do
// instead), and a link_listen open to a network in plain HTTP or not
// started, with why.
func ConfigWarnings(home string) []string {
	cfg, warn, err := loadConfig(home)
	if err != nil || cfg.LinkListen == "" {
		return warn
	}
	if err := checkLinkListen(cfg.LinkListen, cfg.LinkListenPublic); err != nil {
		return append(warn, "link_listen "+cfg.LinkListen+" is not served: "+err.Error())
	}
	host, _, _ := net.SplitHostPort(cfg.LinkListen)
	if !linkLoopback(host) {
		warn = append(warn, "link_listen "+cfg.LinkListen+" is not loopback (link_listen_public): room text, keys "+
			"and membership cross that network in plain HTTP, readable by anyone on it")
	}
	return warn
}

// removeMapRecord removes portmap.json, the record of router mappings
// that 0.6 and earlier kept (D88). Nothing is sent to the router: a
// mapping it names lapses with its lease (a2p2 asked for 2 hours) or is
// removed in the router; the log says so once.
func removeMapRecord(home string) {
	const lapse = "a mapping an earlier version made stays on the router until its lease ends or it is removed there"
	switch err := os.Remove(filepath.Join(home, "portmap.json")); {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		slog.Warn("portmap.json, which a2p2 no longer uses, could not be removed; remove it by hand; "+lapse, "err", err)
	default:
		slog.Warn("removed portmap.json: a2p2 no longer maps ports; " + lapse)
	}
}

// RunOpts are for tests: what Run takes from its caller instead of making.
type RunOpts struct {
	// WaitLock waits for a daemon already running for the home to end and
	// takes over, instead of failing (a2p2 daemon --wait, for services).
	WaitLock bool
	// Listen, if set, makes the peer listener of each run with networking
	// on, instead of listening on the decided address.
	Listen func(addr string) (net.Listener, error)
	// UIListen, if set, makes the page's listener, instead of net.Listen
	// on the address config.json's ui names: a test makes the page's
	// listen fail with it, to see the daemon run without the page.
	UIListen func(addr string) (net.Listener, error)
	// Ready, if set, is called once every listener serves, the first time.
	Ready func()
	// Exchange, if set, is given each run's pull exchange once it exists.
	Exchange func(*node.Exchange)
	// Handler, if set, is called as a local API or page request enters
	// its handler (enter) and as it leaves.
	Handler func(path string, enter bool)
	// LocalKey requires the local key (localkey.go) as on Windows.
	LocalKey bool
}

// Run is the daemon. It returns when ctx ends or a stop is requested.
func Run(ctx context.Context, home, version string) error {
	return RunWith(ctx, home, version, RunOpts{})
}

// CheckUIAddr accepts only a literal loopback address with a port, such as
// 127.0.0.1:7422 or [::1]:7422: it is checked before anything is bound or
// any name is looked up, so the page is never reachable from elsewhere.
func CheckUIAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	ip := net.ParseIP(host)
	if err != nil || port == "" || ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("the page listens only on a loopback IP address with a port, such as %s; not %q "+
			"(fix \"ui\" in config.json)", DefaultUI, addr)
	}
	return nil
}

// RunWith is Run with options, most of them for tests. The home's lock, key, database, the
// page's listener and sessions, and the local socket last the whole process.
// The machine itself (rooms, surfaces, pull and join, and networking) is a
// run inside it, started again in place when a person records a
// networking decision, so the decision applies at once whether or not the
// command that recorded it is still there.
func RunWith(ctx context.Context, home, version string, o RunOpts) (err error) {
	if err := PrepareHome(home); err != nil {
		return err
	}
	for _, w := range HomeWarnings(home) {
		slog.Warn(w)
	}
	// One daemon per home: hold an exclusive lock for the process lifetime.
	if o.WaitLock {
		if service := takeServiceLock(home); service != nil {
			defer service.Close()
		}
	}
	lock, err := takeLock(ctx, home, o.WaitLock)
	if errors.Is(err, errWaitEnded) {
		return nil
	} else if err != nil {
		return err
	}
	defer lock.Close()
	cfg, warn, err := loadConfig(home)
	if err != nil {
		return err
	}
	for _, w := range warn {
		slog.Warn(w)
	}
	if cfg.Name == "" {
		cfg.Name, _ = os.Hostname()
	}
	cfg.Name, _, _ = strings.Cut(cfg.Name, ".") // "host.local" -> "host"
	cfg.Name = core.CleanLabel(cfg.Name)
	uiAddr := cfg.UI
	if uiAddr == "" {
		uiAddr = DefaultUI
	}
	if err := CheckUIAddr(uiAddr); err != nil {
		return err
	}
	var introID, introAddr string
	if cfg.Introducer != "" {
		if introID, introAddr, err = ParseIntroducer(cfg.Introducer); err != nil {
			return err
		}
	}
	umask(0o077) // everything the daemon creates is private to this user
	removeMapRecord(home)
	id, err := peer.LoadIdentity(home)
	if err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(home, "a2p2.db"))
	if err != nil {
		return err
	}
	// Closed last of all, after every handler and loop has returned.
	defer st.Close()

	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go keepLog(ctx, logPath(home), logMax, logEvery) // logfile.go
	// The handlers of the current run; swapped when a run starts.
	var cur atomic.Pointer[handlers]
	// Between runs (start, stop, a networking decision being applied) the
	// local API refuses everything except stop, which must never be lost.
	between := &handlers{ui: stopping, api: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == localapi.StopPath {
			stop()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{}\n"))
			return
		}
		stopping(w, r)
	})}
	cur.Store(between)
	var servers []*http.Server
	defer func() {
		shut, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		for _, srv := range servers {
			_ = srv.Shutdown(shut)
			srv.Close() // waiting reads that outlived the grace period
		}
		slog.Info("a2p2 daemon stopped")
	}()
	base := func(net.Listener) context.Context { return ctx } // requests end when the daemon stops

	// Web UI: loopback only (checked above), a session required. If the
	// port is taken, any port on the same address, said in the log: another
	// local user may be answering on the usual one. If it cannot listen at
	// all, the daemon runs without the page -- messages, the socket and
	// networking do not need it -- and says why once in the log; the ui
	// call and status say it too. The sessions last the process, never
	// stored; a link carries a one-time code (web.Sessions).
	sessions := web.NewSessions()
	uses := &localapi.PersonUses{} // --person away from a terminal, counted for status
	uiListen := func(addr string) (net.Listener, error) { return net.Listen("tcp", addr) }
	if o.UIListen != nil {
		uiListen = o.UIListen
	}
	var uiLn net.Listener
	uiFault := ""
	if uiLn, err = uiListen(uiAddr); err != nil {
		host, _, _ := net.SplitHostPort(uiAddr)
		if uiLn, err = uiListen(net.JoinHostPort(host, "0")); err != nil {
			uiFault, uiLn = err.Error(), nil
			slog.Warn("the page is off: it could not listen on its address or on any free port; "+
				"the daemon runs without it", "wanted", uiAddr, "err", err)
		} else {
			slog.Warn("the page's address is taken, by another program or user; the page is on another port "+
				"(a2p2 ui opens the right one)", "wanted", uiAddr, "ui", uiLn.Addr().String())
		}
	}
	var uiLink func() string
	if uiLn != nil {
		uiLink = func() string { return sessions.Link(uiLn.Addr().String()) }
		uiSrv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { cur.Load().ui.ServeHTTP(w, r) }),
			ReadHeaderTimeout: 5 * time.Second, ReadTimeout: uiReadTimeout, BaseContext: base}
		servers = append(servers, uiSrv)
		go uiSrv.Serve(uiLn)
	}

	// Local API on the Unix socket. We hold the lock, so a leftover socket
	// file is stale and safe to remove.
	sock := sockPath(home)
	_ = os.Remove(sock)
	var api http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { cur.Load().api.ServeHTTP(w, r) })
	_ = os.Remove(localKeyPath(home))
	if localKeyRequired || o.LocalKey { // Windows: localkey.go
		key, err := writeLocalKey(home)
		if err != nil {
			return fmt.Errorf("local key: %w", err)
		}
		defer os.Remove(localKeyPath(home))
		api = requireKey(key, api)
	}
	apiLn, err := listenLocal(sock)
	if err != nil {
		return fmt.Errorf("local socket: %w", err)
	}
	defer os.Remove(sock)
	apiSrv := &http.Server{ReadHeaderTimeout: 5 * time.Second, BaseContext: base, Handler: api}
	servers = append(servers, apiSrv)
	go apiSrv.Serve(apiLn)

	ready := o.Ready
	uiShown := "off" // the log's ui field: where the page is, or that it is off
	if uiLn != nil {
		uiShown = uiLn.Addr().String()
	}
	for {
		restart := make(chan struct{}, 1)
		r := &run{home: home, version: version, cfg: cfg, introID: introID, introAddr: introAddr, id: id, st: st, o: o, cur: &cur, sessions: sessions, uses: uses,
			uiLink: uiLink, uiAddr: uiShown, uiFault: uiFault, stop: stop, restart: restart, between: between}
		again, err := r.serve(ctx, ready)
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			return nil // a stop while a run was starting is no failure
		}
		if err != nil || !again || ctx.Err() != nil {
			return err
		}
		ready = nil
		slog.Info("a2p2 daemon applies a networking decision")
	}
}

// handlers serve the page and the local API for one run.
type handlers struct{ ui, api http.Handler }

var stopping = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "the a2p2 daemon is starting or stopping; try again", http.StatusServiceUnavailable)
})

// run is one run of the machine inside the daemon process.
type run struct {
	home, version string
	cfg           Config
	// introID and introAddr are config.json's introducer, parsed at start.
	introID, introAddr string
	id                 *peer.Identity
	st                 *store.Store
	o                  RunOpts
	cur                *atomic.Pointer[handlers]
	sessions           *web.Sessions
	uses               *localapi.PersonUses
	uiLink             func() string // the page's address with a new one-time code; nil when the page is off
	uiAddr             string
	uiFault            string // why the page is off, when the daemon could not listen for it
	stop               func()
	between            *handlers // served while no run is serving
	restart            chan struct{}

	mu    sync.Mutex
	fault string // why networking on does not listen; empty when it does
}

func (r *run) setFault(s string) {
	r.mu.Lock()
	r.fault = s
	r.mu.Unlock()
}

func (r *run) getFault() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fault
}

// serve runs the machine until the daemon stops (false) or a networking
// decision is recorded (true: run again to apply it).
func (r *run) serve(parent context.Context, ready func()) (again bool, err error) {
	st, o := r.st, r.o
	// Records, the room log, pull and join (DESIGN sections 2 to 4 and 7).
	m := node.NewMachine(st, r.id.Key, node.MachineOpts{})
	rooms, err := node.OpenRooms(parent, m)
	if err != nil {
		return false, err
	}
	if err := m.Prune(parent); err != nil {
		return false, err
	}
	// An expired invite secret does not outlive a crash by the minute
	// before the first tick.
	if err := startupScrub(m.Scrub(parent)); err != nil {
		return false, err
	}
	// Networking is what a person last decided (a2p2 net, recorded in
	// requests); with no decision it is off. An address that
	// cannot be bound leaves the machine running, connecting out, and
	// saying why it does not listen. What a setup permission turned on and
	// nobody used is off first, if the permission ended meanwhile (D98).
	if _, err := rooms.SettleNetwork(parent); err != nil {
		return false, err
	}
	netw, err := node.LoadNetwork(parent, st)
	if err != nil {
		return false, err
	}
	if netw.State == node.NetworkOn && netw.MapPortRemoved {
		slog.Warn("not mapped: " + node.MapPortRemovedText)
	}
	// The proxy a person named, with its credentials from their file
	// (D80); never one from this process's environment. A proxy that
	// cannot be built dials nothing rather than dialling around it.
	creds, err := readProxyCredentials(r.home, netw.Request)
	if err != nil {
		slog.Warn("proxy-credentials not read", "err", err)
	}
	proxy, err := proxyDialer(netw, creds)
	if err != nil {
		slog.Error("the decision's proxy cannot be used; nothing is dialled", "err", err)
		r.setFault("the proxy cannot be used: " + err.Error())
		netw = node.Network{State: node.NetworkOff, Request: netw.Request, At: netw.At}
	}
	var peerLn net.Listener
	if netw.State == node.NetworkOn {
		// "tcp": an unspecified host gives one socket for IPv4 and IPv6; a
		// decision from before IPv6 keeps its IPv4 scope ("tcp4").
		family := "tcp"
		if netw.IPv4Only {
			family = "tcp4"
		}
		listen := func(addr string) (net.Listener, error) { return net.Listen(family, addr) }
		if o.Listen != nil {
			listen = o.Listen
		}
		if peerLn, err = listen(netw.Listen); err != nil {
			r.setFault("not listening: " + err.Error())
			slog.Error("peer listener", "listen", netw.Listen, "err", err)
			peerLn = nil
		}
	}
	defer func() {
		if peerLn != nil {
			peerLn.Close()
		}
	}()
	// The inspectable link's listener (PROTOCOL 11), only while networking
	// is on and config.json names it; a refusal or a failed bind leaves
	// the rest running and is logged (status warns from the config).
	// Nor is it served under a setup permission (D98), whose person was
	// shown the peer listener's address alone, until they run net on.
	linkCovered := netw.Allowance == ""
	if !linkCovered && r.cfg.LinkListen != "" {
		slog.Warn("link listener not started: networking was turned on under a setup permission, which does not cover it", "link_listen", r.cfg.LinkListen)
	}
	var linkLn net.Listener
	if netw.State == node.NetworkOn && linkCovered && r.cfg.LinkListen != "" {
		if err := checkLinkListen(r.cfg.LinkListen, r.cfg.LinkListenPublic); err != nil {
			slog.Error("link listener not started", "link_listen", r.cfg.LinkListen, "err", err)
		} else if linkLn, err = net.Listen("tcp", r.cfg.LinkListen); err != nil {
			slog.Error("link listener", "link_listen", r.cfg.LinkListen, "err", err)
			linkLn = nil
		} else if tcp, ok := linkLn.Addr().(*net.TCPAddr); !r.cfg.LinkListenPublic && (!ok || !tcp.IP.IsLoopback()) {
			// A name such as localhost was resolved to an address that is not
			// loopback: consent was given for loopback only.
			slog.Error("link listener not started", "link_listen", r.cfg.LinkListen, "err", "bound to an address that is not loopback")
			linkLn.Close()
			linkLn = nil
		}
	}
	defer func() {
		if linkLn != nil {
			linkLn.Close()
		}
	}()
	addrs, dropped := advertised(r.cfg, peerLn, netw.IPv4Only)
	var linkAdv []string
	if u := r.cfg.LinkAdvertise; u != "" && netw.State == node.NetworkOn && linkCovered {
		if err := checkLinkAdvertise(u); err != nil {
			dropped = append(dropped, "link_advertise ("+err.Error()+")")
		} else {
			linkAdv = []string{u}
		}
	}
	if len(dropped) > 0 {
		slog.Warn("not advertised", "addrs", strings.Join(dropped, "; "))
	}
	if len(addrs) > node.MaxAddrs {
		addrs = addrs[:node.MaxAddrs]
	}
	// Peers' addresses as last stored (peer_addrs): a machine that does
	// not listen can reach its peers again after a restart. What joins,
	// invites and pulls teach the book it saves itself.
	book, err := node.LoadAddrBook(parent, st)
	if err != nil {
		return false, err
	}
	for _, n := range book.SetLinkPeers(r.cfg.LinkPeers) {
		slog.Warn("link_peers: an entry is not a node id and a link URL; left out", "node", n)
	}
	if proxy != nil {
		book.SetProxied(proxy.Applies)
	}
	usable := liveUsable() // unique-local IPv6 only within its own site, on every dial path
	pulls := peer.NewPullClient(r.id, book)
	pulls.Usable = usable
	pulls.Proxy = proxy
	defer pulls.Close()
	var reach *node.Reacher
	jc := peer.NewJoinClient(r.id)
	jc.Usable = usable
	jc.Proxy = proxy
	// Reachability (PROTOCOL 4.7): the prober tries members' addresses for
	// a2p2 net check and dials back for members that ask; a run that
	// listens asks members to dial back to it. A proxy is only for a
	// machine that connects out only, so the dial-back answerer, which
	// needs a listener, never uses it.
	prober := peer.NewProber(r.id)
	prober.Usable = usable
	prober.Proxy = proxy
	// The Chooser sends each call over the pinned link or, under a link
	// decision, to a link URL a person gave (D81); without one it is the
	// pinned clients alone. It keeps each peer's reachability for status
	// and alerts in every mode.
	var lc *peer.ILinkClient
	if netw.Link {
		lc = peer.NewILinkClient(r.id)
		lc.Proxy = proxy
		defer lc.Close()
	}
	chooser := peer.NewChooser(pulls, peer.NewFileClient(pulls), jc, book,
		peer.ChooserOpts{Link: lc, LinkOnly: netw.LinkOnly, Prober: prober})
	x := node.NewExchange(rooms, chooser, node.ExchangeOpts{Book: book, Addrs: addrs, Links: linkAdv})
	var fileTransport node.FileTransport // none with networking off: nothing is dialled, a fetch queues a want
	if netw.State != node.NetworkOff {
		fileTransport = chooser
	}
	files := node.NewFiles(rooms, fileTransport, node.FilesOpts{})
	x.UseFiles(files)
	if err := files.Start(parent); err != nil {
		return false, err
	}
	if o.Exchange != nil {
		o.Exchange(x)
	}
	joiner := node.NewJoiner(rooms, chooser, node.JoinerOpts{Name: r.cfg.Name, Addrs: addrs})
	if r.introID != "" {
		joiner.SetIntroducer(r.introID, []string{r.introAddr})
	}
	if peerLn != nil {
		reach = node.NewReacher(pulls, node.ReachOpts{Members: rooms.OtherMembers, Book: book,
			Addrs: func() []string { return addrs }})
	}
	surf, err := node.OpenSurface(parent, m, rooms, node.SurfaceOpts{Name: r.cfg.Name, Joiner: joiner, Book: book,
		Addrs: func() []string { return addrs }, Network: netw, NetworkFault: r.getFault, NotMember: x.NotMemberSince,
		Probe: prober, Reach: reach, NotAdvertised: dropped, Links: linkAdv,
		SaveProxyCredentials: func(id, c string) error { return writeProxyCredentials(r.home, id, c) },
		ProxyAuth:            proxy != nil && creds != "", Transports: chooser,
		OnNetwork: func(node.Network) {
			select {
			case r.restart <- struct{}{}:
			default:
			}
		}})
	if err != nil {
		return false, err
	}
	// The addresses of invites accepted here, marked as this machine's
	// person's before anything is dialled: an address loaded from the
	// store counts as another machine's word until then (node.AddrBook).
	if err := surf.SeedBook(parent); err != nil {
		slog.Warn("reading the joins recorded here", "err", err) // their addresses are learned at the next resume
	}

	ctx, stop := context.WithCancel(parent)
	defer stop()
	// gate lets every request handler of this run finish before the run
	// ends (and the store closes after the last), and refuses the ones
	// that start after; a handler's request ends when the run does.
	g := &gate{ctx: ctx, hook: o.Handler}
	var wg sync.WaitGroup
	start := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}
	defer func() {
		// Held (waiting) pulls end at once: peer.Serve cancels every
		// request in progress when ctx ends, before its grace period.
		stop()
		r.cur.Store(r.between)
		g.close()
		wg.Wait()
		files.Close() // before the transports and the store close
	}()
	var h filesPeerHandler
	if peerLn != nil || linkLn != nil {
		js := node.NewJoinServer(rooms)
		js.SetName(r.cfg.Name) // previews give it, display only (PROTOCOL 5.3)
		h = filesPeerHandler{peerHandler{JoinServer: js, rooms: rooms, x: x, g: g, db: node.NewDialBackServer(rooms, prober), reach: reach}, files}
	}
	if linkLn != nil {
		ls, err := peer.NewILinkServer(r.id, h)
		if err != nil {
			return false, err
		}
		ln := linkLn
		linkLn = nil // ServeILink owns it now
		slog.Info("link listener", "link_listen", ln.Addr().String())
		start(func() {
			if err := peer.ServeILink(ctx, ln, ls); err != nil && ctx.Err() == nil {
				slog.Error("link listener stopped", "err", err)
			}
		})
	}
	if peerLn != nil {
		ln := peerLn
		peerLn = nil // Serve owns it now
		start(func() {
			if err := peer.Serve(ctx, ln, r.id, h); err != nil && ctx.Err() == nil {
				r.setFault("not listening: the listener stopped: " + err.Error())
				slog.Error("peer listener stopped", "err", err)
			}
		})
	}
	if netw.State != node.NetworkOff { // off: no scheduler, no join polling, nothing dialled
		start(func() { node.NewScheduler(x, node.SchedOpts{}).Run(ctx) })
		start(func() { resumeJoins(ctx, surf) })
		start(func() { files.Run(ctx, time.Minute) })
		start(func() { chooser.Run(ctx) }) // re-probes pinned addresses in fallback
	}
	if reach != nil {
		start(func() { reach.Run(ctx) })
	}
	start(func() { prune(ctx, m) })
	start(func() { settleAllowed(ctx, surf, rooms) })
	r.cur.Store(&handlers{
		ui: g.wrap(web.Handler(surf, r.sessions)),
		api: g.wrap(localapi.Handler(surf, localapi.Info{
			Version: r.version, UIURL: r.uiLink, UIFault: r.uiFault, PID: os.Getpid(), Stop: r.stop, Uses: r.uses,
		})),
	})
	slog.Info("a2p2 daemon started", "node", core.ShortNode(m.ID), "name", r.cfg.Name, "home", r.home,
		"ui", r.uiAddr, "network", netw.State, "listen", addrs, "fault", r.getFault(), "version", r.version)
	if ready != nil {
		ready()
	}
	select {
	case <-ctx.Done():
		return false, nil
	case <-r.restart:
		return true, nil
	}
}

// gate counts request handlers in flight. close waits for them and makes
// every later one fail, so that none touches the store after it closes.
type gate struct {
	ctx    context.Context // the run's: a request in flight ends with it
	hook   func(path string, enter bool)
	mu     sync.RWMutex
	closed bool
}

func (g *gate) enter() bool {
	g.mu.RLock()
	if g.closed {
		g.mu.RUnlock()
		return false
	}
	return true
}

func (g *gate) leave() { g.mu.RUnlock() }

func (g *gate) close() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
}

func (g *gate) wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.enter() {
			http.Error(w, "the a2p2 daemon is stopping", http.StatusServiceUnavailable)
			return
		}
		defer g.leave()
		if g.hook != nil {
			g.hook(r.URL.Path, true)
			defer g.hook(r.URL.Path, false)
		}
		if g.ctx != nil {
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			defer context.AfterFunc(g.ctx, cancel)()
			r = r.WithContext(ctx)
		}
		h.ServeHTTP(w, r)
	})
}

// errStopping answers a peer while the daemon stops.
var errStopping = errors.New("the a2p2 daemon is stopping")

// resumeJoins follows joins waiting for the admin machine's person: at
// start, then every node.JoinRetry, one poll each.
func resumeJoins(ctx context.Context, s *node.Surface) {
	for {
		if _, err := s.ResumeJoins(ctx, 0); err != nil && ctx.Err() == nil {
			slog.Warn("resuming joins", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(node.JoinRetry):
		}
	}
}

// settleAllowed ends the setup permissions whose time is over, and decides
// again the joins that wait under one (D98): at start, since a restart may
// have come between an accept and its approval, and then every minute.
func settleAllowed(ctx context.Context, s *node.Surface, r *node.Rooms) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if err := s.SettleAllowances(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("looking at the setup permissions", "err", err)
		}
		if err := r.DecideAllowed(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("deciding the joins under setup permissions", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// prune runs the pruning pass hourly, and within a minute of a read
// asking for it.
func prune(ctx context.Context, m *node.Machine) {
	last := time.Now()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		// Withdrawn and expired text leaves the store's files within a
		// minute (requirement D9), not only its tables.
		if err := m.Scrub(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("scrubbing", "err", err)
		}
		if m.PruneDue() || time.Since(last) >= time.Hour {
			last = time.Now()
			if err := m.Prune(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("pruning", "err", err)
			}
		}
	}
}

// peerHandler serves the peer routes, /p/v3/join and /p/v3/pull, each
// call inside the gate.
type peerHandler struct {
	*node.JoinServer
	rooms *node.Rooms
	x     *node.Exchange
	g     *gate
	db    *node.DialBackServer
	reach *node.Reacher
}

// SharesRoom tells the listener which keys are members, so that keys that
// share no room here get only their own small share of its connection
// slots (peer.MemberHandler).
func (h peerHandler) SharesRoom(n string) bool { return h.rooms.SharesRoom(n) }

// KeyOf and IsCurrentMember are the link server's lookups before it
// verifies a request (peer.ILinkMembers): memory only, no gate.
func (h peerHandler) KeyOf(n string) *core.PublicKey { return h.rooms.KeyOf(n) }

func (h peerHandler) IsCurrentMember(n string) bool { return h.rooms.IsCurrentMember(n) }

// Inbound records a connection in for "reachable by peers" (DESIGN 11).
func (h peerHandler) Inbound(from, local string) {
	if h.reach != nil {
		h.reach.ConnectedIn(from, local)
	}
}

func (h peerHandler) DialBack(ctx context.Context, from, source string, q *node.DialBackRequest) (*node.DialBackResponse, *node.PullError) {
	if !h.g.enter() {
		return nil, &node.PullError{Status: http.StatusServiceUnavailable, Code: node.CodeUnavailable, RetryAfter: time.Second}
	}
	defer h.g.leave()
	return h.db.DialBack(ctx, from, source, q)
}

func (h peerHandler) Serve(ctx context.Context, from string, q *node.PullRequest) (*node.PullResponse, error) {
	if !h.g.enter() {
		return nil, errStopping
	}
	defer h.g.leave()
	return h.x.Serve(ctx, from, q)
}

func (h peerHandler) Handle(ctx context.Context, key *core.PublicKey, source string, body []byte) node.JoinReply {
	if !h.g.enter() {
		return node.JoinReply{Status: http.StatusServiceUnavailable, RetryAfter: node.JoinRetry}
	}
	defer h.g.leave()
	return h.JoinServer.Handle(ctx, key, source, body)
}

// HandleShort serves /p/v3/short (peer.ShortHandler) inside the gate.
func (h peerHandler) HandleShort(ctx context.Context, key *core.PublicKey, source string, body []byte) node.JoinReply {
	if !h.g.enter() {
		return node.JoinReply{Status: http.StatusServiceUnavailable, RetryAfter: node.JoinRetry}
	}
	defer h.g.leave()
	return h.JoinServer.HandleShort(ctx, key, source, body)
}

// daemonStart is how long a client waits for a daemon that starts to
// answer.
const daemonStart = 5 * time.Second

// Connect returns a client for the daemon of home. If none runs it leaves
// the start to the service's daemon, if one waits (D100); else, or if that
// one does not answer in time, it starts the daemon in the background.
func Connect(ctx context.Context, home string) (*localapi.Client, error) {
	if err := PrepareHome(home); err != nil {
		return nil, err
	}
	c := Client(home)
	switch err := ping(ctx, c); {
	case err == nil:
		return c, nil
	case localapi.IsVersion(err):
		return nil, err // a daemon of another API runs: starting one cannot help
	}
	if serviceStands(home) {
		if err := answers(ctx, c, daemonStart); err == nil {
			return c, nil
		} else if localapi.IsVersion(err) {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err // the caller gave up: nobody asks for a daemon now
	}
	if err := startDaemon(home); err != nil {
		return nil, err
	}
	if err := answers(ctx, c, daemonStart); err != nil {
		if localapi.IsVersion(err) {
			return nil, err // another binary's daemon took the home first
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("the a2p2 daemon did not start; see %s", filepath.Join(home, "daemon.log"))
	}
	return c, nil
}

// answers waits up to d for the daemon of c to answer; a daemon of another
// API is an answer too (localapi.IsVersion).
func answers(ctx context.Context, c *localapi.Client, d time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	for {
		err := ping(ctx, c)
		if err == nil || localapi.IsVersion(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// startDaemon starts the daemon of home in the background; tests replace it.
var startDaemon = func(home string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// The daemon, under the home's lock, keeps the log's size (logfile.go).
	logf, err := os.OpenFile(logPath(home), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	cmd := daemonCmd(exe, home)
	cmd.Stdout, cmd.Stderr = logf, logf
	if cmd, err = startDetached(cmd); err != nil { // survive the caller's terminal

		return fmt.Errorf("start daemon: %w", err)
	}
	go cmd.Wait()
	return nil
}

// daemonCmd is the command that starts the daemon of home. With an
// absolute home (the default, and the normal case) it runs in its home,
// not in the directory of whoever started it, so that it holds no
// directory someone may want to remove or unmount for as long as it runs.
// A relative home names a place from the caller's working directory, so
// the daemon keeps that directory, as it always has: no path is rewritten,
// since an absolute spelling could pass the socket path limit or, through
// a symlinked directory and "..", name another directory than the one the
// client resolves (D72). The environment is the caller's, with A2P2_HOME
// as given.
func daemonCmd(exe, home string) *exec.Cmd {
	cmd := exec.Command(exe, "daemon")
	if filepath.IsAbs(home) {
		cmd.Dir = home
	}
	cmd.Env = append(os.Environ(), "A2P2_HOME="+home)
	return cmd
}

// WaitStopped waits up to d for the daemon of home to have exited: its
// lock is free. It reports whether it did.
func WaitStopped(home string, d time.Duration) bool {
	f, err := os.OpenFile(filepath.Join(home, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	defer f.Close()
	for deadline := time.Now().Add(d); ; time.Sleep(50 * time.Millisecond) {
		if tryLock(f) == nil {
			unlock(f)
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// SockPath is the local API socket of home.
func SockPath(home string) string { return sockPath(home) }

func ping(ctx context.Context, c *localapi.Client) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return c.Call(ctx, "status", nil, nil)
}

// Running reports whether a daemon is serving home, without starting one.
func Running(ctx context.Context, home string) (*localapi.Client, bool) {
	c := Client(home)
	return c, CheckHome(home) == nil && ping(ctx, c) == nil
}

// startupScrub decides what the startup scrub's error means: a log still
// held by a reader (store.ErrScrubIncomplete) is logged and passed over,
// since the minute ticker tries again; any other error stops the start.
func startupScrub(err error) error {
	if errors.Is(err, store.ErrScrubIncomplete) {
		slog.Warn("scrubbing at startup", "err", err)
		return nil
	}
	return err
}
