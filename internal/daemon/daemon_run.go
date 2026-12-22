package daemon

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

func RunWith(ctx context.Context, home, version string, o RunOpts) (err error) {
	if err := PrepareHome(home); err != nil {
		return err
	}
	for _, w := range HomeWarnings(home) {
		slog.Warn(w)
	}

	if o.WaitLock {
		if service := takeServiceLock(home); service != nil {
			defer releaseLock(service)
		}
	}
	lock, err := takeLock(ctx, home, o.WaitLock)
	if errors.Is(err, errWaitEnded) {
		return nil
	} else if err != nil {
		return err
	}
	defer releaseLock(lock)
	cfg, err := LoadConfig(home)
	if err != nil {
		return err
	}
	if cfg.Name == "" {
		cfg.Name, _ = os.Hostname()
	}
	cfg.Name, _, _ = strings.Cut(cfg.Name, ".")
	cfg.Name = core.CleanLabel(cfg.Name)
	uiAddr := cfg.UI
	if uiAddr == "" {
		uiAddr = DefaultUI
	}
	if err := CheckUIAddr(uiAddr); err != nil {
		return err
	}
	umask(0o077)

	var st *store.Store
	defer func() {
		if st != nil {
			st.Close()
		}
	}()
	var bg sync.WaitGroup
	defer bg.Wait()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	runLog := keepLog
	if o.keepLog != nil {
		runLog = o.keepLog
	}
	bg.Add(1)
	go func() {
		defer bg.Done()
		runLog(ctx, logPath(home), logMax, logEvery)
	}()

	var cur atomic.Pointer[handlers]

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
			srv.Close()
		}
		slog.Info("a2p2 daemon stopped")
	}()
	base := func(net.Listener) context.Context { return ctx }

	sock := sockPath(home)
	_ = os.Remove(sock)
	var api http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { cur.Load().api.ServeHTTP(w, r) })
	_ = os.Remove(localKeyPath(home))
	if localKeyRequired || o.LocalKey {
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
	bg.Add(1)
	go func() {
		defer bg.Done()
		if err := apiSrv.Serve(apiLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("local api server stopped", "err", err)
		}
	}()

	id, err := peer.LoadIdentity(home)
	if err != nil {
		return err
	}
	st, err = store.Open(databasePath(home))
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}

	sessions := web.NewSessions()
	board := node.NewAgentBoard()
	uses := &localapi.PersonUses{}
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
		bg.Add(1)
		go func() {
			defer bg.Done()
			if err := uiSrv.Serve(newConnLimitListener(uiLn, uiMaxConns)); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("ui server stopped", "err", err)
			}
		}()
	}

	ready := o.Ready
	uiShown := "off"
	if uiLn != nil {
		uiShown = uiLn.Addr().String()
	}
	for {
		restart := make(chan struct{}, 1)
		r := &run{board: board, home: home, version: version, cfg: cfg, id: id, st: st, o: o, cur: &cur, sessions: sessions, uses: uses,
			uiLink: uiLink, uiAddr: uiShown, uiFault: uiFault, stop: stop, restart: restart, between: between}
		again, err := r.serve(ctx, ready)
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			return nil
		}
		if err != nil || !again || ctx.Err() != nil {
			return err
		}
		ready = nil
		slog.Info("a2p2 daemon applies a networking decision")
	}
}

func InspectSchema(home string) (store.SchemaReport, error) {
	if err := CheckHome(home); err != nil {
		return store.SchemaReport{}, err
	}
	return store.InspectSchema(databasePath(home))
}

func databasePath(home string) string { return filepath.Join(home, "a2p2.db") }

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

func (c *connLimitConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}
