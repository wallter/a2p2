package daemon

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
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

func (r *run) serve(parent context.Context, ready func()) (again bool, err error) {
	st, o := r.st, r.o

	m := node.NewMachine(st, r.id.Key, node.MachineOpts{Secrets: r.cfg.SecretsEnabled()})
	rooms, err := node.OpenRooms(parent, m)
	if err != nil {
		return false, err
	}
	if err := m.Prune(parent); err != nil {
		return false, err
	}

	if err := startupScrub(m.Scrub(parent)); err != nil {
		return false, err
	}

	if _, err := rooms.SettleNetwork(parent); err != nil {
		return false, err
	}
	netw, err := node.LoadNetwork(parent, st)
	if err != nil {
		return false, err
	}
	var peerLn net.Listener
	if netw.State == node.NetworkOn {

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
	var peerAddr *net.TCPAddr
	if peerLn != nil {
		peerAddr, _ = peerLn.Addr().(*net.TCPAddr)
	}
	getIfs := o.localAddrs
	if getIfs == nil {
		getIfs = localAddrs
	}
	adv := newLiveAdvertised(r.cfg, peerAddr, netw.IPv4Only, getIfs, o.defaultAddrs)
	initAddrs, initDropped := adv.get()
	if len(initDropped) > 0 {
		slog.Warn("not advertised", "addrs", strings.Join(initDropped, "; "))
	}

	book, err := node.LoadAddrBook(parent, st)
	if err != nil {
		return false, err
	}
	usable, invalidateUsable := liveUsableFrom(getIfs)
	pulls := peer.NewPullClient(r.id, book)
	pulls.Usable = usable
	defer pulls.Close()
	var reach *node.Reacher
	jc := peer.NewJoinClient(r.id)
	jc.Usable = usable

	prober := peer.NewProber(r.id)
	prober.Usable = usable
	x := node.NewExchange(rooms, pulls, node.ExchangeOpts{Book: book, Addrs: adv.addrsFn})
	var fileTransport node.FileTransport
	if netw.State != node.NetworkOff {
		fileTransport = peer.NewFileClient(pulls)
	}
	files := node.NewFiles(rooms, fileTransport, node.FilesOpts{})
	x.UseFiles(files)
	if err := files.Start(parent); err != nil {
		return false, err
	}
	var secrets *node.Secrets
	if r.cfg.SecretsEnabled() {
		var secretTransport node.SecretTransport
		if netw.State != node.NetworkOff {
			secretTransport = peer.NewSecretClient(pulls)
		}
		secrets = node.NewSecrets(rooms, secretTransport)
	}
	closeSubsystems := func() {
		files.Close()
		if secrets != nil {
			secrets.Close()
		}
	}
	if o.Exchange != nil {
		o.Exchange(x)
	}
	sched := node.NewScheduler(x, node.SchedOpts{})
	x.OnContact = sched.PeerContact
	joiner := node.NewJoiner(rooms, jc, node.JoinerOpts{Name: r.cfg.Name, Addrs: adv.addrsFn})
	if peerLn != nil {
		reach = node.NewReacher(pulls, node.ReachOpts{Self: m.ID, Members: rooms.OtherMembers, Book: book,
			Addrs: adv.addrsFn})
	}
	surf, err := node.OpenSurface(parent, m, rooms, node.SurfaceOpts{Name: r.cfg.Name, Joiner: joiner, Book: book,
		Addrs: adv.addrsFn, Network: netw, NetworkFault: r.getFault, NotMember: x.NotMemberSince,
		Probe: prober, Reach: reach, NotAdvertised: adv.notAdvertisedFn, AgentStatus: r.board, OnReached: sched.PeerContact,
		OnNetwork: func(node.Network) {
			select {
			case r.restart <- struct{}{}:
			default:
			}
		}})
	if err != nil {
		closeSubsystems()
		return false, err
	}

	ctx, stop := context.WithCancel(parent)
	defer stop()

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

		stop()
		r.cur.Store(r.between)
		g.close()
		wg.Wait()
		surf.Close()
		closeSubsystems()
	}()
	var h filesPeerHandler
	if peerLn != nil {
		js := node.NewJoinServer(rooms)
		js.SetName(r.cfg.Name)
		h = filesPeerHandler{peerHandler{JoinServer: js, rooms: rooms, x: x, g: g, db: node.NewDialBackServer(rooms, prober), reach: reach}, files, node.NewSecretServer(rooms)}
	}
	if peerLn != nil {
		ln := peerLn
		peerLn = nil
		start(func() {
			if err := peer.Serve(ctx, ln, r.id, h); err != nil && ctx.Err() == nil {
				r.setFault("not listening: the listener stopped: " + err.Error())
				slog.Error("peer listener stopped", "err", err)
			}
		})
	}
	if netw.State != node.NetworkOff {
		start(func() { sched.Run(ctx) })
		start(func() {
			onNetChange := func(reason string) {
				adv.invalidate()
				invalidateUsable()
				sched.NetChanged(reason)
			}
			newNetWatchFrom(o.schedOpts, onNetChange, func() []netip.AddrPort { return memberTargets(rooms, book) }, getIfs).run(ctx)
		})
		start(func() { resumeJoins(ctx, surf) })
	}
	start(func() { files.Run(ctx, time.Minute) })
	if secrets != nil {
		start(func() { secrets.Run(ctx, node.SecretsInterval) })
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
		"ui", r.uiAddr, "network", netw.State, "listen", initAddrs, "fault", r.getFault(), "version", r.version)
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
