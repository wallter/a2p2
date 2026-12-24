package peer

import (
	"net"
	"strconv"
	"time"
)

// Handler is everything the peer listener serves. It is one interface so that
// a forgotten method fails the build instead of dropping a route.
type Handler interface {
	JoinHandler
	PullHandler
	DialBackHandler
	FileHandler
	// Inbound is told of each request of a known machine, with the local address it reached.
	Inbound(from, local string)
	// OtherVersion is told of a member that asked for a pull of another wire version.
	OtherVersion(from string)
	// SharesRoom says whether a machine is a member of a room held here.
	SharesRoom(node string) bool
	// Control is the route of Remote Control; nil leaves it out.
	Control() *Control
}

var (
	dialTimeout    = 3 * time.Second
	requestTimeout = 15 * time.Second
	maxClients     = 256

	maxConns         = 256
	maxPerKey        = 16
	maxStrangerConns = 32
	maxPendingConns  = 64
	maxKnownPending  = 16
	maxKnownPerGroup = 4
	maxPerSource     = 8
	maxPerSlash56    = 16
	maxPerSlash48    = 32
	maxKnownSources  = 1024
	knownSourceLife  = 24 * time.Hour
	handshakeTimeout = 5 * time.Second
	strangerLife     = 15 * time.Second
)

func validAddr(a string) bool {
	host, port, err := net.SplitHostPort(a)
	if err != nil || host == "" {
		return false
	}
	p, err := strconv.Atoi(port)
	return err == nil && p > 0 && p < 65536
}
