package node

import "time"

// AddrMismatch is the last time one address of a peer presented a certificate
// that is not the peer's own, and the issuer that certificate claimed. It
// lives in memory only, and is never an authority: it only explains why the
// address does not work.
type AddrMismatch struct {
	Addr   string    `json:"addr"`
	Issuer string    `json:"issuer,omitempty"`
	At     time.Time `json:"at"`
}

// Mismatch records that addr of node presented a certificate that does not
// match node's pinned identity. A later mismatch of the same address replaces it.
func (b *AddrBook) Mismatch(node, addr, issuer string, at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mismatches == nil {
		b.mismatches = map[string]map[string]AddrMismatch{}
	}
	if b.mismatches[node] == nil {
		b.mismatches[node] = map[string]AddrMismatch{}
	}
	b.mismatches[node][addr] = AddrMismatch{Addr: addr, Issuer: issuer, At: at}
}

// Mismatches returns the addresses of node whose last mismatch is no older
// than QuietAfter at now, in address order of the book.
func (b *AddrBook) Mismatches(node string, now time.Time) []AddrMismatch {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []AddrMismatch
	for _, a := range b.m[node].addrList() {
		if m, ok := b.mismatches[node][a]; ok && now.Sub(m.At) <= QuietAfter {
			out = append(out, m)
		}
	}
	return out
}

func (e *bookEntry) addrList() []string {
	if e == nil {
		return nil
	}
	out := make([]string, len(e.addrs))
	for i, a := range e.addrs {
		out[i] = a.Addr
	}
	return out
}

func (b *AddrBook) forgetMismatch(node, addr string) {
	delete(b.mismatches[node], addr)
}
