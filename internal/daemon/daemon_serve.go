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

	"github.com/wallter/a2p2/internal/addrbook"
	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/door"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/peer"
	"github.com/wallter/a2p2/internal/prompts"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/sessions"
	"github.com/wallter/a2p2/internal/web"
	"github.com/wallter/a2p2/internal/wire"
)

func (r *run) serve(parent context.Context, ready func()) (again bool, err error) {
	st, o := r.st, r.o

	m := node.NewMachine(st, r.id.Key, node.MachineOpts{})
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
	runStart := time.Now()
	var peerLn net.Listener
	var listen func(string) (net.Listener, error)
	if netw.State == node.NetworkOn {

		family := "tcp"
		if netw.IPv4Only {
			family = "tcp4"
		}
		listen = func(addr string) (net.Listener, error) { return net.Listen(family, addr) }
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

	book, err := addrbook.LoadBook(parent, st)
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
	var fileTransport wire.FileTransport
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
	sched := node.NewScheduler(x, node.SchedOpts{})
	x.OnContact = sched.PeerContact
	joiner := node.NewJoiner(rooms, jc, node.JoinerOpts{Name: r.cfg.Name, Addrs: adv.addrsFn})
	if peerLn != nil {
		reach = node.NewReacher(pulls, node.ReachOpts{Self: m.ID, Members: rooms.OtherMembers, Book: book,
			Addrs: adv.addrsFn})
	}
	grants := make(chan struct{}, 1)
	var entry *door.Door // made below, as board is, before anything runs at the same time
	var board *prompts.Board
	surf, err := node.OpenSurface(parent, m, rooms, node.SurfaceOpts{Name: r.cfg.Name, Joiner: joiner, Book: book,
		Live:  sessions.New(parent, r.home, func() map[string]error { return board.Trouble() }).List,
		Alive: sessions.Running,
		Addrs: adv.addrsFn, Network: netw, NetworkFault: r.getFault, NotMember: x.NotMemberSince,
		Probe: prober, Reach: reach, NotAdvertised: adv.notAdvertisedFn, AgentStatus: r.board, OnReached: sched.PeerReached,
		OnGrants: func() {
			signal(grants)
			if board != nil {
				board.Look()
			}
			if entry != nil {
				entry.GrantsChanged()
			}
		}, OnNetwork: func(node.Network) { signal(r.restart) }})
	if err == nil {
		err = r.useRemoteEntries(parent, surf)
	}
	if err != nil {
		files.Close()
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
		m.KeepClock(context.WithoutCancel(ctx))
		surf.Close()
		files.Close()
	}()
	claude := sessions.NewClaudePrompts(r.home)
	board = newBoard(ctx, surf, append(sessions.PromptSources(r.home), claude)...)
	side := newRemoteSide(surf, board, r.version, grants)
	if o.remote != nil {
		side = *o.remote
	}
	ctl, keepLinks := newControl(r.id, book, rooms, g, usable, side)
	others := remote.NewComputers(ctx, ctl, surf.OtherComputers)
	others.Heard, others.Silent = surf.HeardFrom, surf.SilentText
	entry = r.newDoor(ctx, surf, board, others, g)
	if netw.State == node.NetworkOff {
		ctl.Close()
	}
	var h filesPeerHandler
	if peerLn != nil {
		js := node.NewJoinServer(rooms)
		js.SetName(r.cfg.Name)
		h = filesPeerHandler{peerHandler{JoinServer: js, rooms: rooms, x: x, g: g, db: node.NewDialBackServer(rooms, prober), reach: reach, ctl: ctl}, files}
	}
	netChange := make(chan struct{}, 1)
	if peerLn != nil {
		ln := peerLn
		peerLn = nil
		start(func() {
			if err := peer.Serve(ctx, ln, r.id, h); err != nil && ctx.Err() == nil {
				_ = ln.Close()
				adv.disable()
				r.setFault("not listening: the listener stopped: " + err.Error())
				slog.Error("peer listener stopped", "err", err)
				if listen != nil {
					r.retryListen(ctx, listen, netw.Listen, netChange, runStart)
				}
			}
		})
	} else if netw.State == node.NetworkOn && listen != nil {
		start(func() { r.retryListen(ctx, listen, netw.Listen, netChange, runStart) })
	}
	if netw.State != node.NetworkOff {
		start(func() { sched.Run(ctx) })
		linkChange := make(chan struct{}, 1)
		start(func() { keepLinks(ctx, linkChange) })
		start(func() {
			onNetChange := func(reason string) {
				adv.invalidate()
				invalidateUsable()
				select {
				case netChange <- struct{}{}:
				default:
				}
				sched.NetChanged(reason)
				ctl.Reset()
				signal(linkChange)
			}
			newNetWatchFrom(o.schedOpts, onNetChange, func() []netip.AddrPort { return memberTargets(rooms, book) }, getIfs).run(ctx)
		})
		start(func() { resumeJoins(ctx, surf) })
	}
	start(func() { files.Run(ctx, time.Minute) })
	if reach != nil {
		start(func() { reach.Run(ctx) })
	}
	start(func() { prune(ctx, m, r.home) })
	start(func() { settleAllowed(ctx, surf, rooms) })
	entry.Open()
	start(entry.Run)
	start(func() { board.Run(ctx) })
	r.cur.Store(&handlers{
		ui: g.wrap(web.Handler(surf, r.sessions, others, board)),
		api: g.wrap(localapi.Handler(surf, localapi.Info{
			Version: r.version, UIURL: r.uiLink, UIFault: r.uiFault, PID: os.Getpid(), Stop: r.stop, Uses: r.uses,
			Database: databasePath(r.home), Computers: others, Door: localapi.Door{Set: entry.Set, Status: entry.Status}, Claude: claude,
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

const (
	listenRetryBase   = 5 * time.Second
	listenRetryMax    = 60 * time.Second
	listenRetryMinGap = 5 * time.Second
)

func (r *run) retryListen(ctx context.Context, listen func(string) (net.Listener, error), addr string, netChange <-chan struct{}, runStart time.Time) {
	base := r.o.retryBase
	if base <= 0 {
		base = listenRetryBase
	}
	maxDelay := r.o.retryMax
	if maxDelay <= 0 {
		maxDelay = listenRetryMax
	}
	minGap := r.o.retryMinGap
	if minGap <= 0 {
		minGap = listenRetryMinGap
	}
	delay := base
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		fromTimer := false
		select {
		case <-ctx.Done():
			return
		case <-netChange:
			timer.Stop()
		case <-timer.C:
			fromTimer = true
		}
		ln, err := listen(addr)
		if err == nil {
			_ = ln.Close()
			if wait := minGap - time.Since(runStart); wait > 0 {
				t := time.NewTimer(wait)
				select {
				case <-ctx.Done():
					t.Stop()
					return
				case <-t.C:
				}
			}
			slog.Info("peer listener available again; restarting networking", "listen", addr)
			select {
			case r.restart <- struct{}{}:
			default:
			}
			return
		}
		r.setFault("not listening: " + err.Error())
		if fromTimer {
			delay = min(2*delay, maxDelay)
		} else {
			delay = base
		}
		timer.Reset(delay)
	}
}
