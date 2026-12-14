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
	addrs, dropped := advertised(r.cfg, peerLn, netw.IPv4Only)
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
	usable := liveUsable() // unique-local IPv6 only within its own site, on every dial path
	pulls := peer.NewPullClient(r.id, book)
	pulls.Usable = usable
	defer pulls.Close()
	var reach *node.Reacher
	jc := peer.NewJoinClient(r.id)
	jc.Usable = usable
	// Reachability (PROTOCOL 4.7): the prober tries members' addresses for
	// a2p2 net check and dials back for members that ask; a run that
	// listens asks members to dial back to it.
	prober := peer.NewProber(r.id)
	prober.Usable = usable
	x := node.NewExchange(rooms, pulls, node.ExchangeOpts{Book: book, Addrs: addrs})
	var fileTransport node.FileTransport // none with networking off: nothing is dialled, a fetch queues a want
	if netw.State != node.NetworkOff {
		fileTransport = peer.NewFileClient(pulls)
	}
	files := node.NewFiles(rooms, fileTransport, node.FilesOpts{})
	x.UseFiles(files)
	if err := files.Start(parent); err != nil {
		return false, err
	}
	if o.Exchange != nil {
		o.Exchange(x)
	}
	joiner := node.NewJoiner(rooms, jc, node.JoinerOpts{Name: r.cfg.Name, Addrs: addrs})
	if peerLn != nil {
		reach = node.NewReacher(pulls, node.ReachOpts{Members: rooms.OtherMembers, Book: book,
			Addrs: func() []string { return addrs }})
	}
	surf, err := node.OpenSurface(parent, m, rooms, node.SurfaceOpts{Name: r.cfg.Name, Joiner: joiner, Book: book,
		Addrs: func() []string { return addrs }, Network: netw, NetworkFault: r.getFault, NotMember: x.NotMemberSince,
		Probe: prober, Reach: reach, NotAdvertised: dropped, AgentStatus: r.board,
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
	if peerLn != nil {
		js := node.NewJoinServer(rooms)
		js.SetName(r.cfg.Name) // previews give it, display only (PROTOCOL 5.3)
		h = filesPeerHandler{peerHandler{JoinServer: js, rooms: rooms, x: x, g: g, db: node.NewDialBackServer(rooms, prober), reach: reach}, files}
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
