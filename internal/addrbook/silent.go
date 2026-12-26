package addrbook

import "time"

// silentFails is how many dials in a row an address must fail before the
// computer behind it counts as silent: one can fail by chance.
const silentFails = 2

// Silent returns the addresses of a computer and since when none of them has
// answered. It returns none while one of them may still answer, and for a
// computer that this one does not dial.
func (b *Book) Silent(node string) (addrs []string, since time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.m[node]
	if e == nil {
		return nil, since
	}
	for _, a := range e.addrs {
		if _, refused := b.rule(node, a.Addr); refused != "" {
			continue
		}
		if a.Fails < silentFails {
			return nil, time.Time{}
		}
		if a.Failed.After(since) {
			since = a.Failed
		}
		addrs = append(addrs, a.Addr)
	}
	return addrs, since
}
