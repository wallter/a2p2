package node

import (
	"context"

	"github.com/wallter/a2p2/internal/store"
)

// The downloads nobody waits for: files that a room keeps, and wants whose author can be dialled now. They run beside
// the loop of Run, so that a slow computer holds up no list, want or clean-up of another room.

// besideAtOnce bounds them, with one for each computer: the other core.FileTransfers are for what somebody asked for.
const besideAtOnce = 2

// besideDownloads is under Files.mu.
type besideDownloads struct {
	authors map[string]bool // downloading from them now
	later   map[string]bool // rooms with a want that found no place
}

// downloadBeside gets the wanted files of a room from their authors, those of one author after each other.
func (f *Files) downloadBeside(room string, wants []store.FileWant) {
	by := map[string][]store.FileWant{}
	var authors []string
	for _, w := range wants {
		if by[w.Author] == nil {
			authors = append(authors, w.Author)
		}
		by[w.Author] = append(by[w.Author], w)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range authors {
		if f.beside.authors[a] || len(f.beside.authors) >= besideAtOnce {
			f.beside.later[room] = true
			continue
		}
		if f.backgroundLocked(func() { f.besideFrom(room, a, by[a]) }) {
			f.beside.authors[a] = true
		}
	}
}

func (f *Files) besideFrom(room, author string, wants []store.FileWant) {
	for _, w := range wants {
		ctx, cancel := context.WithTimeout(f.base, f.life)
		_, _ = f.download(ctx, room, w.Msg, w.SHA384, []string{author})
		cancel()
	}
	f.mu.Lock()
	delete(f.beside.authors, author)
	later := f.beside.later
	f.beside.later = map[string]bool{}
	f.mu.Unlock()
	for r := range later {
		f.Soon(r)
	}
}
