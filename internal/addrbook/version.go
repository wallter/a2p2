package addrbook

// Two machines whose wire versions differ use different paths, and each answers the other's pulls with 404. Without
// this note a person would only see that nothing arrives. It is kept in memory: the next pull that is answered ends it.
// A refusal does not: the rate limit, for one, refuses before it looks at the path.

// OtherVersion notes that node speaks another wire version.
func (b *Book) OtherVersion(node string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.otherVersion) < maxBookNodes {
		b.otherVersion[node] = true
	}
}

// SameVersion ends the note.
func (b *Book) SameVersion(node string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.otherVersion, node)
}

func (b *Book) HasOtherVersion(node string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.otherVersion[node]
}
