package daemon

// RunWith: one run of the daemon — the home's lock, key, database, the
// machine and its servers.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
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
	umask(0o077) // everything the daemon creates is private to this user
	// The store is opened after the socket exists, so a stop is heard
	// while it opens, and closed last of all, after every handler and
	// loop has returned.
	var st *store.Store
	defer func() {
		if st != nil {
			st.Close()
		}
	}()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go keepLog(ctx, logPath(home), logMax, logEvery) // logfile.go
	// The handlers of the current run; swapped when a run starts.
	var cur atomic.Pointer[handlers]
	// Between runs (start, stop, a networking decision being applied) the
	// local API refuses everything except stop, which must never be lost.
	between := &handlers{ui: stopping, api: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == localapi.Prefix+"stop" {
			stop()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{}\n"))
			return
		}
		localapi.StartingOrStopping(w)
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

	// Local API on the Unix socket, first, so that a stop is heard while
	// the daemon starts (06d-tools). We hold the lock, so a leftover socket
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
	apiSrv := &http.Server{
		ReadHeaderTimeout: localReadHeaderTimeout,
		IdleTimeout:       localIdleTimeout,
		MaxHeaderBytes:    localMaxHeaderBytes,
		BaseContext:       base,
		Handler:           api,
	}
	servers = append(servers, apiSrv)
	go apiSrv.Serve(apiLn)

	id, err := peer.LoadIdentity(home)
	if err != nil {
		return err
	}
	st, err = store.Open(databasePath(home))
	if err != nil {
		return err
	}
	if ctx.Err() != nil { // stopped while starting
		return nil
	}

	// Web UI: loopback only (checked above), a session required. If the
	// port is taken, any port on the same address, said in the log: another
	// local user may be answering on the usual one. If it cannot listen at
	// all, the daemon runs without the page -- messages, the socket and
	// networking do not need it -- and says why once in the log; the ui
	// call and status say it too. The sessions last the process, never
	// stored; a link carries a one-time code (web.Sessions).
	sessions := web.NewSessions()
	stale, _ := cfg.StatusStaleAfter() // checked when the config was loaded
	board := node.NewAgentBoard(stale)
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
		uiSrv := &http.Server{
			Handler:           http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { cur.Load().ui.ServeHTTP(w, r) }),
			ReadHeaderTimeout: localReadHeaderTimeout,
			ReadTimeout:       uiReadTimeout,
			IdleTimeout:       localIdleTimeout,
			MaxHeaderBytes:    localMaxHeaderBytes,
			BaseContext:       base,
		}
		servers = append(servers, uiSrv)
		go uiSrv.Serve(newConnLimitListener(uiLn, uiMaxConns))
	}

	ready := o.Ready
	uiShown := "off" // the log's ui field: where the page is, or that it is off
	if uiLn != nil {
		uiShown = uiLn.Addr().String()
	}
	for {
		restart := make(chan struct{}, 1)
		r := &run{board: board, home: home, version: version, cfg: cfg, id: id, st: st, o: o, cur: &cur, sessions: sessions, uses: uses,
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

// InspectSchema uses the same home checks as a read-only version query.
// It does not prepare a home, acquire the daemon lock or open the store for writing.
func InspectSchema(home string) (store.SchemaReport, error) {
	if err := CheckHome(home); err != nil {
		return store.SchemaReport{}, err
	}
	return store.InspectSchema(databasePath(home))
}

func databasePath(home string) string { return filepath.Join(home, "a2p2.db") }

// Local HTTP listener bounds for the Unix socket API and loopback web UI.
// uiMaxConns bounds concurrent TCP connections on the loopback UI listener so
// another local user cannot exhaust file descriptors or goroutines.
const (
	uiMaxConns             = 64
	localReadHeaderTimeout = 5 * time.Second
	localIdleTimeout       = 60 * time.Second
	localMaxHeaderBytes    = 16 << 10
)

type connLimitListener struct {
	net.Listener
	sem    chan struct{}
	closed chan struct{}
	once   sync.Once
}

func newConnLimitListener(ln net.Listener, limit int) net.Listener {
	return &connLimitListener{Listener: ln, sem: make(chan struct{}, limit), closed: make(chan struct{})}
}

func (l *connLimitListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return l.Listener.Close()
}

func (l *connLimitListener) Accept() (net.Conn, error) {
	select {
	case l.sem <- struct{}{}:
	case <-l.closed:
		return nil, net.ErrClosed
	}
	c, err := l.Listener.Accept()
	if err != nil {
		<-l.sem
		return nil, err
	}
	return &connLimitConn{Conn: c, sem: l.sem}, nil
}

type connLimitConn struct {
	net.Conn
	sem  chan struct{}
	once sync.Once
}

func (c *connLimitConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { <-c.sem })
	return err
}

// CloseWrite forwards half-close to *net.TCPConn so net/http's lingering close
// sends FIN instead of RST after an early 4xx response.
func (c *connLimitConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}
