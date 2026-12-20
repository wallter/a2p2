// INVARIANT: Model of secret delivery S1 to S5 (FINDINGS.md); never imported by the daemon; compared with the code only through the scenario names in FINDINGS.md.
package delivery

import "sort"

const (
	SecretBudget = 3
	SecretMaxTTL = 1440
)

type SecretWorld struct {
	Now      int
	Author   MachineID
	machines []MachineID
	members  map[MachineID]bool
	listed   map[MachineID]bool
	sent     bool
	expires  int
	size     map[MachineID]int
	carrier  map[MachineID]bool
	voided   map[MachineID]bool
	ram      map[MachineID]*secretCopy
	tomb     map[MachineID]bool
	granted  map[MachineID]int
	cut      map[MachineID]bool
	flight   []secretPut
	withdrew bool
}

type secretCopy struct {
	expires int
	size    int
}

type secretPut struct {
	to        MachineID
	remaining int
	size      int
}

func NewSecretWorld(author MachineID, others ...MachineID) *SecretWorld {
	w := &SecretWorld{Author: author, machines: append([]MachineID{author}, others...), members: map[MachineID]bool{},
		listed: map[MachineID]bool{}, carrier: map[MachineID]bool{}, voided: map[MachineID]bool{},
		ram: map[MachineID]*secretCopy{}, tomb: map[MachineID]bool{}, granted: map[MachineID]int{}, cut: map[MachineID]bool{}, size: map[MachineID]int{}}
	for _, m := range w.machines {
		w.members[m] = true
	}
	return w
}

func (w *SecretWorld) used(m MachineID) int {
	if c := w.ram[m]; c != nil {
		return c.size
	}
	return 0
}

func (w *SecretWorld) Send(to []MachineID, size, ttl int) bool {
	if w.sent || size <= 0 || size > SecretBudget || ttl <= 0 {
		return false
	}
	w.sent = true
	w.expires = w.Now + min(ttl, SecretMaxTTL)
	for _, m := range to {
		w.listed[m] = true
	}
	w.carrier[w.Author] = true
	w.ram[w.Author] = &secretCopy{expires: w.expires, size: size}
	w.size[w.Author] = size
	return true
}

func (w *SecretWorld) live(m MachineID) *secretCopy {
	c := w.ram[m]
	if c == nil {
		return nil
	}
	if w.Now >= c.expires {
		delete(w.ram, m)
		w.tomb[m] = true
		return nil
	}
	return c
}

func (w *SecretWorld) Take(m MachineID) bool {
	if w.voided[m] || w.live(m) == nil {
		return false
	}
	return w.carrier[m]
}

func (w *SecretWorld) serve(from MachineID) (int, int, bool) {
	c := w.live(w.Author)
	if c == nil || w.voided[w.Author] || !w.members[from] || !w.listed[from] || from == w.Author {
		return 0, 0, false
	}
	return c.size, c.expires - w.Now, true
}

func (w *SecretWorld) admit(m MachineID, size, remaining int) {
	w.live(m)
	if w.voided[m] || !w.carrier[m] || !w.members[m] || w.tomb[m] || remaining <= 0 || w.ram[m] != nil || w.used(m)+size > SecretBudget {
		return
	}
	w.ram[m] = &secretCopy{expires: w.Now + min(remaining, SecretMaxTTL), size: size}
	w.granted[m] = w.Now + min(remaining, SecretMaxTTL)
}

func (w *SecretWorld) Reachable(m MachineID) bool { return !w.cut[m] && !w.cut[w.Author] }

func (w *SecretWorld) Fetch(m MachineID) {
	if m == w.Author || !w.sent || !w.Reachable(m) || w.live(m) != nil {
		return
	}
	if size, remaining, ok := w.serve(m); ok {
		w.admit(m, size, remaining)
	}
}

func (w *SecretWorld) Push(m MachineID) {
	c := w.live(w.Author)
	if c == nil || w.voided[w.Author] || m == w.Author || !w.listed[m] || !w.members[m] {
		return
	}
	w.flight = append(w.flight, secretPut{to: m, remaining: c.expires - w.Now, size: c.size})
}

func (w *SecretWorld) Deliver() {
	if len(w.flight) == 0 {
		return
	}
	p := w.flight[0]
	w.flight = w.flight[1:]
	if w.Reachable(p.to) {
		w.admit(p.to, p.size, p.remaining)
	}
}

func (w *SecretWorld) Pull(m MachineID) {
	if m == w.Author || !w.sent || !w.Reachable(m) {
		return
	}
	w.carrier[m] = true
	if w.withdrew {
		w.void(m)
	}
	if !w.members[m] {
		w.void(m)
	}
}

func (w *SecretWorld) void(m MachineID) {
	w.voided[m] = true
	w.tomb[m] = true
	delete(w.ram, m)
}

func (w *SecretWorld) Withdraw() {
	if !w.sent || w.withdrew {
		return
	}
	w.withdrew = true
	w.void(w.Author)
}

func (w *SecretWorld) Remove(m MachineID) {
	if m == w.Author || !w.members[m] {
		return
	}
	w.members[m] = false
}

func (w *SecretWorld) Restart(m MachineID) {
	delete(w.ram, m)
	delete(w.tomb, m)
	if m == w.Author {
		w.flight = nil
	}
}

func (w *SecretWorld) Cut(m MachineID, off bool) { w.cut[m] = off }

func (w *SecretWorld) Advance(d int) { w.Now += d }

func (w *SecretWorld) Tick() {
	for _, m := range w.machines {
		w.live(m)
		if m != w.Author && (w.voided[m] || !w.members[m] && w.carrier[m] && w.Reachable(m)) {
			w.Pull(m)
		}
	}
}

func (w *SecretWorld) Readable(m MachineID) bool {
	if !w.Take(m) {
		return false
	}
	if m == w.Author {
		return true
	}
	return w.carrier[m]
}

func (w *SecretWorld) Violation() string {
	ms := append([]MachineID(nil), w.machines...)
	sort.Slice(ms, func(i, j int) bool { return ms[i] < ms[j] })
	for _, m := range ms {
		if w.used(m) > SecretBudget {
			return string(m) + " exceeds the budget"
		}
		c := w.ram[m]
		if c == nil {
			continue
		}
		if m != w.Author && c.expires != w.granted[m] {
			return string(m) + " has a local expiry other than receipt plus the stated remaining time"
		}
		if w.Take(m) {
			switch {
			case m != w.Author && !w.listed[m]:
				return string(m) + " reads a secret it was not listed for"
			case m == w.Author && w.Now >= w.expires, m != w.Author && w.Now >= w.granted[m]:
				return string(m) + " reads after its own expiry"
			case w.voided[m] || m == w.Author && w.withdrew:
				return string(m) + " reads after applying the withdrawal or removal"
			}
		}
	}
	return ""
}
