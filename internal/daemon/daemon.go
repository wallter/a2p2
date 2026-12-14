// Package daemon assembles a machine: home directory, key, database, the
// next version's path (records, room log, pull, join), local API, peer
// listener and web UI. It also knows how to find or start the daemon from
// another process.
//
// This file holds Run and the run they make; the home, the addresses,
// RunWith, the serve loop, the gate, the background, the peer routes
// and the client are in the daemon_*.go files, named for what they do.
package daemon

import (
	"context"
	"fmt"
	"net"
	"sync"
	"sync/atomic"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/peer"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/web"
)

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

// run is one run of the machine inside the daemon process.
type run struct {
	// board is what the local agents are doing (D116): one per process, so a
	// networking change, which serves again, keeps it.
	board         *node.AgentBoard
	home, version string
	cfg           Config
	id            *peer.Identity
	st            *store.Store
	o             RunOpts
	cur           *atomic.Pointer[handlers]
	sessions      *web.Sessions
	uses          *localapi.PersonUses
	uiLink        func() string // the page's address with a new one-time code; nil when the page is off
	uiAddr        string
	uiFault       string // why the page is off, when the daemon could not listen for it
	stop          func()
	between       *handlers // served while no run is serving
	restart       chan struct{}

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
