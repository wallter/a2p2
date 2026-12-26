package store

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/wallter/a2p2/internal/core"
)

// searchWorld holds messages of random texts, some of them edited.
func searchWorld(t *testing.T, g *rand.Rand, texts int) *Store {
	t.Helper()
	pieces := []string{"needle", "NEEDLE", "Needle", "nee", "dle", "k", "K", "\u212a", "\u0130", "i", "\n", "\t", `"`, `\`, `\u006e`, "/", "<n>", "&",
		" ", "é", "É", "\u2028", "n", "word", "key", "\u212aey", "ki\u0130", "😀"}
	s, _ := openTest(t)
	a := testKey("a")
	seq, prev := int64(1), ""
	put := func(f core.RecordFields) *core.VerifiedRecord {
		f.Seq, f.Prev, f.Created = seq, prev, t0.Add(time.Duration(g.IntN(texts))*time.Second)
		r := mk(t, a, f)
		if _, err := s.Write(t.Context(), t0, func(*Reader) (*core.VerifiedRecord, error) { return r, nil }); err != nil {
			t.Fatal(err)
		}
		seq, prev = seq+1, r.ID()
		return r
	}
	for range texts {
		var b strings.Builder
		b.WriteString("t")
		for range g.IntN(5) {
			b.WriteString(pieces[g.IntN(len(pieces))])
		}
		m := put(core.RecordFields{Text: b.String()})
		if g.IntN(8) == 0 {
			put(core.RecordFields{Kind: core.KindReplace, Ref: m.ID(), Version: 1, Text: "changed"})
		}
	}
	return s
}

func TestASearchPassesOnlyMessagesThatDoNotHoldTheWord(t *testing.T) {
	t.Parallel()
	words := []string{"needle", "n", "k", "key", "i", "ki", "word", "nword", "absent", "u006e", `\`, `"`, "/", "<n>", "&", "é", "t", " ", "\n", "u003c"}
	for seed := range uint64(6) {
		s := searchWorld(t, rand.New(rand.NewPCG(seed, 1)), 150)
		if err := s.View(t.Context(), func(rd *Reader) error {
			for _, word := range words {
				var want, got []string
				note := func(to *[]string, p Place, holds, referenced bool) {
					if holds || referenced {
						*to = append(*to, fmt.Sprint(p, referenced))
					} else {
						*to = append(*to, fmt.Sprint(p))
					}
				}
				holds := func(r ReadRecord) bool { return strings.Contains(strings.ToLower(r.Fields.Text), word) }
				placeOf := func(r ReadRecord) Place { return Place{r.Fields.Created.UTC(), r.Author, r.Fields.Seq, r.ID} }
				if err := rd.ReadHistory(testRoom, Place{}, 1000, func(r ReadRecord, ref bool) { note(&want, placeOf(r), holds(r), ref) }); err != nil {
					return err
				}
				var at Place
				for n := 40; n == 40; {
					n = 0
					if err := rd.SearchHistory(testRoom, at, 40, word, func(p Place) {
						n, at = n+1, p
						p.Created = p.Created.UTC()
						note(&got, p, false, false)
					}, func(r ReadRecord, ref bool) {
						n, at = n+1, placeOf(r)
						note(&got, at, holds(r), ref)
					}); err != nil {
						return err
					}
				}
				if !slices.Equal(want, got) {
					t.Errorf("seed %d: a search for %q differs from a walk of all messages", seed, word)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestASearchDecodesOnlyWhatMayHoldTheWord(t *testing.T) {
	t.Parallel()
	s, _ := openTest(t)
	a, prev := testKey("a"), ""
	for i := range int64(20) {
		text := "nothing to see"
		if i == 7 {
			text = "a Needle"
		}
		r := mk(t, a, core.RecordFields{Text: text, Seq: i + 1, Prev: prev})
		if _, err := s.Write(t.Context(), t0, func(*Reader) (*core.VerifiedRecord, error) { return r, nil }); err != nil {
			t.Fatal(err)
		}
		prev = r.ID()
	}
	if err := s.View(t.Context(), func(rd *Reader) error {
		passed := 0
		err := rd.SearchHistory(testRoom, Place{}, 100, "needle", func(Place) { passed++ }, func(ReadRecord, bool) {})
		if passed != 19 || rd.read != 1 {
			t.Errorf("passed %d and decoded %d of 20 messages, want 19 and 1", passed, rd.read)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyTheKnownLettersBeyondASCIIHaveASmallLetterInIt(t *testing.T) {
	t.Parallel()
	for r := rune(0x80); r <= unicode.MaxRune; r++ {
		if low := strings.ToLower(string(r)); strings.IndexFunc(low, func(c rune) bool { return c < 0x80 }) >= 0 {
			if !slices.ContainsFunc(smallByRune, func(b []byte) bool { return string(b) == string(r) }) {
				t.Errorf("%U becomes %q", r, low)
			}
		}
	}
}

func TestABodyThatWritesLettersAsEscapesMayHoldAnyWord(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]bool{
		`{"text":"\u006eeedle"}`:   true,
		`{"text":"a NeedLe"}`:      true,
		"{\"text\":\"\u212aing\"}": true,
		`{"text":"a thread"}`:      false,
		``:                         false,
	} {
		var small []byte
		if got := mayHold([]byte(body), []byte("needle"), &small); got != want {
			t.Errorf("%s: %v, want %v", body, got, want)
		}
	}
}
