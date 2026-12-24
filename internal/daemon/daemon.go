package daemon

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/peer"
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/web"
)

type RunOpts struct {
	WaitLock bool

	Listen func(addr string) (net.Listener, error)

	UIListen func(addr string) (net.Listener, error)

	Ready func()

	Exchange func(*node.Exchange)

	Handler func(path string, enter bool)

	LocalKey bool

	// Link calls other computers for Remote Control. Without one, none can be reached.
	Link remote.Link

	keepLog      func(ctx context.Context, path string, max int64, every time.Duration)
	localAddrs   func() []ifAddr
	defaultAddrs func() []netip.Addr
	schedOpts    node.SchedOpts
	remote       *remoteSide
	retryBase    time.Duration
	retryMax     time.Duration
	retryMinGap  time.Duration
}

func CheckUIAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	ip := net.ParseIP(host)
	if err != nil || port == "" || ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("the page listens only on a loopback IP address with a port, such as %s; not %q "+
			"(fix \"ui\" in config.json)", DefaultUI, addr)
	}
	return nil
}

type run struct {
	board         *node.AgentBoard
	home, version string
	cfg           Config
	id            *peer.Identity
	st            *store.Store
	o             RunOpts
	cur           *atomic.Pointer[handlers]
	sessions      *web.Sessions
	uses          *localapi.PersonUses
	uiLink        func() string
	uiAddr        string
	uiFault       string
	stop          func()
	between       *handlers
	restart       chan struct{}

	mu    sync.Mutex
	fault string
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
