package prompts

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// PageUse is how long after its last request the page of this computer counts
	// as one where a person could answer.
	PageUse = 10 * time.Minute
	// sourceAgain is the wait before a program that was not there is tried again.
	sourceAgain = 30 * time.Second
	// lookAgain is how often it is checked that somebody could still answer.
	lookAgain = time.Minute
	// answerFor bounds giving one answer to a program.
	answerFor = 8 * time.Second

	// MaxText bounds a text. A longer one is cut and can only be denied.
	MaxText = 32 << 10
	maxOpen = 32 // prompts of one program
	maxPast = 64 // ended prompts that are remembered, to say what became of them
)

// The errors of Answer that a person can read.
var (
	ErrChanged  = errors.New("the prompt is not the one that was shown: look at it again")
	ErrNotWhole = errors.New("a2p2 cannot show all of this prompt, so it can only be denied here; allow it in the session itself")
	ErrVerdict  = errors.New("a prompt is answered with once or deny")
	ErrFailed   = errors.New("the answer did not reach the session: answer in the session itself")
)

// Card is an open prompt as a person sees it. ID is random and of the Board; an
// answer names it together with Hash, which covers all that is shown.
type Card struct {
	Prompt
	Hash string `json:"hash"`
}

// Board holds the open prompts of all programs. The programs are watched only
// while somebody could answer. A nil *Board has none.
type Board struct {
	granted func() bool // whether another computer may answer here now
	sources []Source
	look    chan struct{}
	now     func() time.Time

	mu     sync.Mutex
	page   time.Time // the last use of the page here
	open   []*entry
	past   []ended
	change int
	run    string
	odd    map[string]error // why a program is not watched, by its harness
}

type entry struct {
	Card
	source  int
	program string // its ID in the program
}

type ended struct {
	card Card // without its text
	as   Outcome
}

// NewBoard makes the Board of a daemon; it shows nothing before Run.
func NewBoard(granted func() bool, sources ...Source) *Board {
	return &Board{granted: granted, sources: sources, look: make(chan struct{}, 1), now: time.Now, run: rand.Text(), odd: map[string]error{}}
}

// PageUsed says that the person's page of this computer asked for something.
func (b *Board) PageUsed() {
	if b == nil {
		return
	}
	b.mu.Lock()
	began := b.now().Sub(b.page) >= PageUse
	b.page = b.now()
	b.mu.Unlock()
	if began {
		b.Look()
	}
}

// Look says that somebody may have begun or ceased to be able to answer. It does
// not block.
func (b *Board) Look() {
	select {
	case b.look <- struct{}{}:
	default:
	}
}

func (b *Board) wanted() bool {
	b.mu.Lock()
	page := b.now().Sub(b.page) < PageUse
	b.mu.Unlock()
	return page || b.granted()
}

// Run watches the programs while somebody could answer, until ctx ends.
func (b *Board) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if b.wanted() {
			b.watchAll(ctx)
			continue
		}
		select { // nothing runs meanwhile, not even a clock
		case <-ctx.Done():
		case <-b.look:
		}
	}
}

// watchAll returns when nobody could answer any more.
func (b *Board) watchAll(ctx context.Context) {
	ctx, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer stop()
	for i := range b.sources {
		wg.Go(func() { b.watch(ctx, i) })
	}
	again := time.NewTicker(lookAgain)
	defer again.Stop()
	for ctx.Err() == nil && b.wanted() {
		select {
		case <-ctx.Done():
		case <-b.look:
		case <-again.C:
		}
	}
}

func (b *Board) watch(ctx context.Context, source int) {
	for ctx.Err() == nil {
		b.trouble(source, nil)
		err := b.sources[source].Run(ctx, func(ps []Prompt) {
			if ctx.Err() == nil {
				b.set(source, ps)
			}
		})
		b.drop(source)
		if ctx.Err() != nil {
			return
		}
		b.trouble(source, err)
		slog.Debug("permission prompts are not watched", "harness", b.sources[source].Harness(), "err", err)
		select {
		case <-ctx.Done():
		case <-time.After(sourceAgain):
		}
	}
}

func (b *Board) trouble(source int, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.odd[b.sources[source].Harness()] = err
}

// Trouble tells for each harness why its prompts are not watched although somebody
// could answer; nil: they are, or there is no need.
func (b *Board) Trouble() map[string]error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return maps.Clone(b.odd)
}

// set takes the open prompts of a program. One that stays as it was keeps its ID.
func (b *Board) set(source int, ps []Prompt) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(ps) > maxOpen {
		ps = ps[:maxOpen]
	}
	at := func(program string) int {
		return slices.IndexFunc(ps, func(p Prompt) bool { return p.ID == program })
	}
	for _, e := range slices.Clone(b.open) {
		if e.source != source {
			continue
		}
		if i := at(e.program); i < 0 {
			b.end(e, Already)
		} else if ps[i].Lost {
			b.end(e, Gone)
		}
	}
	for _, p := range ps {
		if p.Lost {
			continue
		}
		p.Harness = b.sources[source].Harness()
		p.Whole = p.Whole && len(p.Text) <= MaxText && utf8.ValidString(p.Text) &&
			p.Session != "" && p.Folder != "" && p.Tool != "" && p.Text != ""
		p.Text = cut(p.Text)
		c := Card{Prompt: p, Hash: hash(p)}
		i := slices.IndexFunc(b.open, func(e *entry) bool { return e.source == source && e.program == p.ID })
		switch {
		case i < 0:
			c.ID = rand.Text()
			b.open = append(b.open, &entry{Card: c, source: source, program: p.ID})
			b.change++
		case b.open[i].Hash != c.Hash:
			c.ID = b.open[i].ID // an answer to the text before is refused
			b.open[i].Card = c
			b.change++
		}
	}
}

func (b *Board) drop(source int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range slices.Clone(b.open) {
		if e.source == source {
			b.end(e, Gone)
		}
	}
}

// end is called with b.mu held.
func (b *Board) end(e *entry, as Outcome) {
	i := slices.Index(b.open, e)
	if i < 0 {
		return
	}
	b.open = slices.Delete(b.open, i, i+1)
	card := e.Card
	card.Text = ""
	b.past = append(b.past, ended{card, as})
	b.past = b.past[max(0, len(b.past)-maxPast):]
	b.change++
}

// Open lists the open prompts, the one that waits longest first. version is
// another text after any change, and empty if there are none.
func (b *Board) Open() (cards []Card, version string) {
	if b == nil {
		return nil, ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range b.open {
		cards = append(cards, e.Card)
	}
	slices.SortStableFunc(cards, func(x, y Card) int { return cmp.Or(x.Since.Compare(y.Since), cmp.Compare(x.ID, y.ID)) })
	if len(cards) > 0 {
		version = b.run + "/" + strconv.Itoa(b.change)
	}
	return cards, version
}

// Answer gives a person's answer to the prompt id whose Hash was shown. The first
// one counts; card says for the log what was answered, a late one without its text.
func (b *Board) Answer(ctx context.Context, id, shown string, v Verdict) (card Card, as Outcome, err error) {
	if v != Once && v != Deny {
		return card, "", ErrVerdict
	}
	if b == nil {
		return card, Gone, nil
	}
	b.mu.Lock()
	i := slices.IndexFunc(b.open, func(e *entry) bool { return subtle.ConstantTimeCompare([]byte(e.ID), []byte(id)) == 1 })
	if i < 0 {
		as = Gone
		if j := slices.IndexFunc(b.past, func(p ended) bool { return p.card.ID == id }); j >= 0 {
			card, as = b.past[j].card, b.past[j].as
		}
		b.mu.Unlock()
		return card, as, nil
	}
	e := b.open[i]
	card = e.Card
	switch {
	case subtle.ConstantTimeCompare([]byte(e.Hash), []byte(shown)) != 1:
		err = ErrChanged
	case v == Once && !e.Whole:
		err = ErrNotWhole
	default:
		b.end(e, Already) // before the program is asked: whoever comes next is second
	}
	b.mu.Unlock()
	if err != nil {
		return card, "", err
	}
	// The person has answered, also if the page is closed now.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), answerFor)
	defer cancel()
	as, err = b.sources[e.source].Answer(ctx, e.program, v)
	if err != nil {
		// Its text could hold the prompt.
		slog.Warn("a permission prompt was not answered", "harness", e.Harness)
		b.became(id, Gone)
		return card, "", ErrFailed
	}
	if as == Gone {
		b.became(id, Gone)
	}
	return card, as, nil
}

func (b *Board) became(id string, as Outcome) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.past {
		if b.past[i].card.ID == id {
			b.past[i].as = as
		}
	}
}

func hash(p Prompt) string {
	j, _ := json.Marshal([]any{p.Harness, p.Session, p.Name, p.Folder, p.Tool, p.Text, p.Whole})
	sum := sha512.Sum384(j)
	return hex.EncodeToString(sum[:])
}

// cut leaves the beginning of a text that is too long, at the end of a character.
func cut(s string) string {
	if len(s) <= MaxText {
		return s
	}
	n := MaxText
	for n > 0 && s[n]&0xc0 == 0x80 {
		n--
	}
	return s[:n]
}
