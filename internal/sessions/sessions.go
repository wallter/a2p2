// Package sessions asks the harnesses of this computer which agent sessions are
// open and what each is doing.
//
// Interface: New and Lister.List, and PromptSources for permission prompts. A
// harness is one adapter (claude.go, codex.go, opencode.go) with the method list;
// to add one, add it to New.
//
// Never:
//   - start a harness, its server or a model turn: what does not run is a note;
//   - fail as a whole because one harness does;
//   - ask without a limit on time, size and number;
//   - store or log what a harness answers. It is text from outside, cut here and
//     escaped by whoever shows it.
package sessions

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/wallter/a2p2/internal/node"
)

const (
	askFor   = 5 * time.Second // for one harness, all its homes together
	keepFor  = 5 * time.Second // that one answer serves everybody who asks
	maxBytes = 1 << 20         // of one answer
	maxOpen  = 100             // sessions of one harness
	maxText  = 200             // characters of a name or a line
	maxPath  = 1024
)

// harness is the adapter of one harness.
type harness interface {
	name() string
	// list returns the open sessions it could read. Its error is a note for the
	// person: own words, nothing the harness wrote.
	list(ctx context.Context) ([]node.LiveSession, error)
}

// Lister asks when somebody asks and shares the answer for keepFor.
type Lister struct {
	ctx       context.Context
	harnesses []harness
	unwatched func() map[string]error

	mu   sync.Mutex
	last *answer
}

type answer struct {
	done  chan struct{} // closed when the rest is there
	at    time.Time
	found node.LiveSessions
}

// New makes the Lister of a daemon with the home a2p2Home, which works until
// ctx ends. unwatched tells for a harness why its permission prompts are not
// watched, by an error of its Source; that becomes a note too.
func New(ctx context.Context, a2p2Home string, unwatched func() map[string]error) *Lister {
	p := userPlaces(a2p2Home)
	return &Lister{ctx: ctx, unwatched: unwatched, harnesses: []harness{claude{p}, codex{p}, opencode{p}}}
}

// List returns the sessions of all harnesses. The answer is shared: do not
// change it.
func (l *Lister) List(ctx context.Context) (node.LiveSessions, error) {
	l.mu.Lock()
	a := l.last
	if a == nil || a.old() {
		a = &answer{done: make(chan struct{})}
		l.last = a
		go l.ask(a) // not with ctx: others may wait for the same answer
	}
	l.mu.Unlock()
	select {
	case <-a.done:
		return a.found, nil
	case <-ctx.Done():
		return node.LiveSessions{}, ctx.Err()
	}
}

func (a *answer) old() bool {
	select {
	case <-a.done:
		return time.Since(a.at) > keepFor
	default:
		return false
	}
}

func (l *Lister) ask(a *answer) {
	ctx, cancel := context.WithTimeout(l.ctx, askFor)
	defer cancel()
	type part struct {
		open []node.LiveSession
		err  error
	}
	parts := make([]part, len(l.harnesses))
	var wg sync.WaitGroup
	for i, h := range l.harnesses {
		wg.Go(func() { parts[i].open, parts[i].err = h.list(ctx) })
	}
	wg.Wait()
	var unwatched map[string]error
	if l.unwatched != nil {
		unwatched = l.unwatched()
	}
	for i, p := range parts {
		name := l.harnesses[i].name()
		if len(p.open) > maxOpen {
			p.open = p.open[:maxOpen]
			p.err = errors.Join(p.err, errMany)
		}
		for _, s := range p.open {
			s.Harness = name
			s.Name, s.Model, s.Doing = clip(s.Name, maxText), clip(s.Model, maxText), clip(s.Doing, maxText)
			s.ID, s.Folder = clip(s.ID, maxText), clip(s.Folder, maxPath)
			a.found.Sessions = append(a.found.Sessions, s)
		}
		if p.err != nil {
			a.found.Notes = append(a.found.Notes, node.SessionNote{Harness: name, Text: strings.ReplaceAll(p.err.Error(), "\n", "; ")})
		}
		// A program that is not there says so above.
		if err := unwatched[name]; err != nil && !errors.Is(err, errNotInstalled) && !errors.Is(err, errNotRunning) {
			a.found.Notes = append(a.found.Notes, node.SessionNote{Harness: name, Text: promptNote(err)})
		}
	}
	a.at = time.Now()
	close(a.done)
}

var (
	errMany         = errors.New("only the first 100 sessions are listed")
	errNotInstalled = errors.New("not installed")
	errNotRunning   = errors.New("not running")
	errSlow         = errors.New("no answer in time")
	errUnreadable   = errors.New("gave an answer that a2p2 cannot read (a version too old or too new?)")
)

// promptNote uses own words only: the error may hold what the program wrote.
func promptNote(err error) string {
	why := errUnreadable
	if errors.Is(err, errSlow) {
		why = errSlow
	}
	return "permission prompts can be answered only in the session: " + why.Error()
}

// each asks every home of a harness. A home where nothing runs is worth a note
// only if no other one answered.
func each(ctx context.Context, homes []string, ask func(ctx context.Context, home string) ([]node.LiveSession, error)) ([]node.LiveSession, error) {
	var open []node.LiveSession
	var failed error
	answered := false
	for _, home := range homes {
		s, err := ask(ctx, home)
		open = append(open, s...)
		switch {
		case ctx.Err() != nil:
			return open, errSlow
		case err == nil:
			answered = true
		case !errors.Is(err, errNotRunning) && failed == nil:
			failed = err
		}
	}
	switch {
	case failed != nil || answered:
		return open, failed
	case len(homes) == 0:
		return nil, errNotInstalled
	}
	return nil, errNotRunning
}

// clip makes one line of at most n characters.
func clip(s string, n int) string {
	if len(s) > 4*n { // before the work on each character
		s = s[:4*n]
	}
	s = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, "?"), func(r rune) bool {
		return r == '\n' || r == '\r' || r == '\t' || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
	}), " ")
	if r := []rune(s); len(r) > n {
		s = string(r[:n-1]) + "…"
	}
	return s
}

func fromMillis(ms float64) time.Time {
	if ms <= 0 || ms > 1e14 {
		return time.Time{}
	}
	return time.UnixMilli(int64(ms)).UTC()
}
