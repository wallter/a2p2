package peer

// This file holds the Handler the listener needs and the limits every
// part uses; the certificate, the server, the listener, the connections,
// the guard and the rate limit are in the transport_*.go files, named
// for what they do.

import (
	"net"
	"strconv"
	"time"
)

// Handler is what the listener needs from the node: the join exchange
// (node.JoinServer) and the pull exchange (node.Exchange). The requester's
// node id passed to each is always the one the TLS handshake proved.
type Handler interface {
	JoinHandler
	PullHandler
}

// Wire limits and timeouts. Variables only so tests can shorten them.
var (
	dialTimeout    = 3 * time.Second
	requestTimeout = 15 * time.Second
	maxClients     = 256 // cached per-destination HTTP clients

	// Inbound connections are counted in three pools (PROTOCOL 4.6), so
	// that keys that share no room here can never take a member's slot.
	maxConns         = 256 // connections of keys that are members of a room held here
	maxPerKey        = 16  // of those, connections of one key
	maxStrangerConns = 32  // connections of keys that share no room here, joiners among them
	maxPendingConns  = 64  // connections still in the TLS handshake
	maxKnownPending  = 16  // more of those, kept for source groups a member came from lately
	maxKnownPerGroup = 4   // of those kept slots, the most one source group holds at once
	maxPerSource     = 8   // handshaking and stranger connections from one IPv4 address or IPv6 /64
	maxPerSlash56    = 16  // the same from one IPv6 /56
	maxPerSlash48    = 32  // the same from one IPv6 /48
	maxKnownSources  = 1024
	knownSourceLife  = 24 * time.Hour
	handshakeTimeout = 5 * time.Second
	strangerLife     = 15 * time.Second // the longest a stranger's connection is kept
)

// validAddr accepts host:port with a non-empty host and a numeric port.
func validAddr(a string) bool {
	host, port, err := net.SplitHostPort(a)
	if err != nil || host == "" {
		return false
	}
	p, err := strconv.Atoi(port)
	return err == nil && p > 0 && p < 65536
}
