package node

import (
	"context"
	"slices"

	"github.com/wallter/a2p2/internal/store"
)

// The downloads nobody waits for: files that a room keeps, and wants whose author can be dialled now. They run beside
// the loop of Run, so that a slow computer holds up no list, want or clean-up of another room.

// besideAtOnce bounds them, with one for each computer: the other core.FileTransfers are for what somebody asked for.
const besideAtOnce = 2

// besideDownloads is under Files.mu. A place that is free goes to the author who had one the longest ago.
type besideDownloads struct {
	authors map[string]bool // downloading from them now
	later   map[besideWant]bool
	had     map[string]int // when each author had a place last, counted in places
	places  int
}

// besideWant is a room that wants files of an author and found no place.
type besideWant struct{ room, author string }

func newBeside() besideDownloads {
	return besideDownloads{authors: map[string]bool{}, later: map[besideWant]bool{}, had: map[string]int{}}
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
	b := &f.beside
	for w := range b.later {
		if w.room == room {
			delete(b.later, w)
		}
	}
	slices.SortStableFunc(authors, func(x, y string) int { return b.had[x] - b.had[y] })
	for _, a := range authors {
		if b.authors[a] || len(b.authors)+b.before(a) >= besideAtOnce {
			b.later[besideWant{room, a}] = true
			continue
		}
		if f.backgroundLocked(func() { f.besideFrom(room, a, by[a]) }) {
			b.authors[a] = true
		}
	}
	if len(b.authors) < besideAtOnce {
		f.wakeBeside(room)
	}
}

// before counts the authors that wait for a place and come before a.
func (b *besideDownloads) before(a string) int {
	first := map[string]bool{}
	for w := range b.later {
		if !b.authors[w.author] && b.had[w.author] < b.had[a] {
			first[w.author] = true
		}
	}
	return len(first)
}

// wakeBeside lets the rooms that wait for a place ask again, all but one.
func (f *Files) wakeBeside(but string) {
	rooms := map[string]bool{but: true}
	for w := range f.beside.later {
		if !rooms[w.room] {
			rooms[w.room] = true
			f.Soon(w.room)
		}
	}
}

// besideFrom gives its place back after a file if another download waits for one:
// a computer that answers nothing takes minutes for each.
func (f *Files) besideFrom(room, author string, wants []store.FileWant) {
	for i, w := range wants {
		ctx, cancel := context.WithTimeout(f.base, f.life)
		_, _ = f.download(ctx, room, w.Msg, w.SHA384, []string{author})
		cancel()
		if f.leaveBeside(room, author, i == len(wants)-1) {
			return
		}
	}
}

// leaveBeside gives the place back if it was the last file or others wait.
func (f *Files) leaveBeside(room, author string, last bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := &f.beside
	if !last && len(b.later) == 0 {
		return false
	}
	delete(b.authors, author)
	b.places++
	b.had[author] = b.places
	if !last {
		b.later[besideWant{room, author}] = true
	}
	f.wakeBeside("")
	return true
}
