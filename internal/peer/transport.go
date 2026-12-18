package peer

import (
	"net"
	"strconv"
	"time"
)

type Handler interface {
	JoinHandler
	PullHandler
}

var (
	dialTimeout    = 3 * time.Second
	requestTimeout = 15 * time.Second
	maxClients     = 256
	maxRetired     = 4 * maxClients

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
