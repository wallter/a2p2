package node

import "github.com/wallter/a2p2/internal/display"

// Two machines whose wire versions differ use different paths, and each answers the other's pulls with 404. Without
// this note a person would only see that nothing arrives. It is kept in memory: the next exchange that works ends it.

// OtherVersion notes that node speaks another wire version.
func (b *AddrBook) OtherVersion(node string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.otherVersion) < maxBookNodes {
		b.otherVersion[node] = true
	}
}

// SameVersion ends the note.
func (b *AddrBook) SameVersion(node string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.otherVersion, node)
}

func (b *AddrBook) HasOtherVersion(node string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.otherVersion[node]
}

// OtherVersion is told by the listener that a member asked for a pull of another wire version.
func (x *Exchange) OtherVersion(peer string) {
	if x.book != nil {
		x.book.OtherVersion(peer)
	}
}

func OtherVersionText(name string) string {
	return "No messages pass between this machine and " + display.EscapeDisplay(name) + ": their a2p2 versions do not " +
		"fit together. Nothing is lost; the messages wait. Update a2p2 on the older one (a2p2 version shows it)."
}
