package node

import (
	"slices"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

const (
	MismatchForeign      = "foreign_certificate"
	MismatchOtherMachine = "other_machine"
)

type AddrMismatch struct {
	Addr   string    `json:"addr"`
	Kind   string    `json:"kind"`
	Issuer string    `json:"issuer,omitempty"`
	At     time.Time `json:"at"`
}

func (b *AddrBook) Mismatch(node, addr, kind, issuer string, at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.m[node]
	if e == nil {
		return
	}
	if i := slices.IndexFunc(e.addrs, func(a store.PeerAddr) bool { return a.Addr == addr }); i >= 0 {
		e.addrs[i].MismatchKind, e.addrs[i].MismatchIssuer, e.addrs[i].MismatchAt = kind, issuer, at
	}
}

func (b *AddrBook) Mismatches(node string, now time.Time) []AddrMismatch {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.m[node]
	if e == nil {
		return nil
	}
	var out []AddrMismatch
	for _, a := range e.addrs {
		if !a.MismatchAt.IsZero() && now.Sub(a.MismatchAt) <= QuietAfter {
			out = append(out, AddrMismatch{Addr: a.Addr, Kind: a.MismatchKind, Issuer: a.MismatchIssuer, At: a.MismatchAt})
		}
	}
	return out
}
