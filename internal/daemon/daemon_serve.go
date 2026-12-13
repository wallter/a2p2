package daemon

// serve: the machine runs inside the daemon process until a stop or a
// networking decision ends it.

import (
	"context"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/peer"
	"github.com/wallter/a2p2/internal/web"
)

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
