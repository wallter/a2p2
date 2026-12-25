// Package door lets a phone or tablet of the person use the page of this
// computer from elsewhere (D233). It has a loopback listener of its own, at
// which HTTPS arrives from Tailscale Serve or another proxy on this computer,
// and nothing of the local page behind it: only the plain files, the sign-in and
// the operations of internal/remote. door.go opens and closes it, guard.go says
// which requests are looked at, signin.go how a device gets in, handler.go what
// it can do then.
package door

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/web"
)

const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 30 * time.Second
	idleTimeout       = 60 * time.Second
	// writeTimeout covers a whole request: reading it, the call and, for at
	// least 20 s, a reader that is slow to take the answer.
	writeTimeout = 60 * time.Second

	maxHeaderBytes = 16 << 10

	// retryEvery is how often a port that was taken is tried again.
	retryEvery = 30 * time.Second
	// saidEvery is the least time between two log lines for the same refusal.
	saidEvery = time.Minute
)

type Opts struct {
	Surface *node.Surface
	Remote  *remote.Door
	// Listen opens the loopback listener with its cap of connections.
	Listen func(addr string) (net.Listener, error)
	// Wrap is put around the handler; nil: nothing is.
	Wrap func(http.Handler) http.Handler
}

// Door is the door of one daemon, open or closed.
type Door struct {
	o   Opts
	ctx context.Context
	run string // tells the page that the same daemon answers

	mu    sync.Mutex // of what follows, and held while the door opens or closes
	set   node.Door
	srv   *http.Server
	fault string

	behind atomic.Pointer[http.Handler] // what the open door serves: the handler of set

	seenMu sync.Mutex
	why    string // of the last refusal
	whyAt  time.Time

	tokens tokens
	live   live

	writeTimeout time.Duration
}

// New makes a closed door. It closes for good when ctx ends.
func New(ctx context.Context, o Opts) *Door {
	return &Door{o: o, ctx: ctx, run: web.Random(16), writeTimeout: writeTimeout}
}

// Status is what a person reads about the door.
func (d *Door) Status(ctx context.Context) (st localapi.DoorResp, err error) {
	d.mu.Lock()
	if d.set.On {
		st = localapi.DoorResp{On: true, Origin: d.set.Origin, Owner: d.set.Owner, Listen: address(d.set.Port), Fault: d.fault}
	}
	d.mu.Unlock()
	d.seenMu.Lock()
	st.Refused, st.RefusedAt = d.why, localapi.Time(d.whyAt)
	d.seenMu.Unlock()
	st.Devices, err = d.o.Surface.Devices(ctx)
	return st, err
}

func address(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }

// Open opens the door if the person left it on. It comes before Run and before
// anybody can ask for the status.
func (d *Door) Open() {
	set, err := d.o.Surface.LoadDoor(d.ctx)
	if err != nil {
		slog.Error("door: reading the setting", "err", err)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.set = set
	d.open()
}

// Run tries again while the port of the door is taken, and closes the door when
// the context of New ends.
func (d *Door) Run() {
	t := time.NewTicker(retryEvery)
	defer t.Stop()
	for {
		select {
		case <-d.ctx.Done():
			d.mu.Lock()
			d.close()
			d.mu.Unlock()
			return
		case <-t.C:
			d.mu.Lock()
			d.open()
			d.mu.Unlock()
		}
	}
}

// Set opens the door as set says, or closes it, and remembers that. Unless it is
// remembered, nothing changes: not the open door and not the codes that wait.
func (d *Door) Set(ctx context.Context, set node.Door) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ctx.Err() != nil {
		return errors.New("the daemon is stopping")
	}
	if set.On && d.set.On {
		set.Port = d.set.Port // the proxy points at it
	}
	var ln net.Listener
	if set.On && d.srv == nil {
		var err error
		if ln, err = d.o.Listen(address(set.Port)); err != nil { // another program has the port: any other will do
			ln, err = d.o.Listen(address(0))
		}
		if err != nil {
			return fmt.Errorf("the door could not listen: %w", err)
		}
		set.Port = portOf(ln)
	}
	if err := d.o.Surface.SaveDoor(ctx, set); err != nil {
		if ln != nil {
			ln.Close()
		}
		return err
	}
	d.set, d.fault = set, ""
	d.o.Surface.ForgetWaitingDevices()
	h := d.handler(set)
	d.behind.Store(&h)
	if ln != nil {
		d.serve(ln)
	}
	if !set.On {
		d.close()
	}
	slog.Warn("the door for a phone was changed (a2p2 remote door)", "on", set.On, "origin", set.Origin, "port", set.Port)
	return nil
}

func portOf(ln net.Listener) int {
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	n, _ := strconv.Atoi(port)
	return n
}

// open is called with d.mu held. It does nothing if the door is off or open.
func (d *Door) open() {
	if !d.set.On || d.srv != nil || d.ctx.Err() != nil {
		return
	}
	ln, err := d.o.Listen(address(d.set.Port))
	if err != nil {
		if d.fault == "" {
			slog.Error("the door for a phone is on and cannot listen; it is tried again", "port", d.set.Port, "err", err)
		}
		d.fault = err.Error()
		return
	}
	d.fault = ""
	h := d.handler(d.set)
	d.behind.Store(&h)
	d.serve(ln)
}

// serve is called with d.mu held.
func (d *Door) serve(ln net.Listener) {
	var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*d.behind.Load()).ServeHTTP(w, r) })
	if d.o.Wrap != nil {
		h = d.o.Wrap(h)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: readHeaderTimeout, ReadTimeout: readTimeout, WriteTimeout: d.writeTimeout,
		IdleTimeout: idleTimeout, MaxHeaderBytes: maxHeaderBytes, BaseContext: func(net.Listener) context.Context { return d.ctx }}
	d.srv = srv
	go func() {
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("the door for a phone stopped", "err", err)
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.srv == srv {
				d.srv, d.fault = nil, err.Error()
			}
		}
	}()
}

// close is called with d.mu held. Requests under way end.
func (d *Door) close() {
	if d.srv != nil {
		_ = d.srv.Close()
		d.srv = nil
	}
}
