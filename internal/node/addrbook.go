package node

import (
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

const maxBookNodes = 4096

const timeFormat = "2006-01-02T15:04:05.000Z"

const (
	addrDropAfter = 24 * time.Hour
	addrDropFails = 5
)

type AddrBook struct {
	saveMu sync.Mutex
	mu     sync.Mutex
	m      map[string]*bookEntry
	st     *store.Store

	otherVersion map[string]bool // machines that speak another wire version
}

type bookEntry struct {
	addrs []store.PeerAddr
	seen  time.Time

	given map[string]bool
}

func (b *AddrBook) canDial(node string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.m[node]
	return e != nil && len(e.addrs) > 0
}

type DialAddr struct {
	Addr string
	Good bool
}

func NewAddrBook() *AddrBook {
	return &AddrBook{m: map[string]*bookEntry{}, otherVersion: map[string]bool{}}
}
