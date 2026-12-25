package sessions

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

type fakeHarness struct {
	label string
	asked atomic.Int32
	open  []node.LiveSession
	err   error
	takes time.Duration
}

func (f *fakeHarness) name() string { return f.label }

func (f *fakeHarness) list(ctx context.Context) ([]node.LiveSession, error) {
	f.asked.Add(1)
	select {
	case <-time.After(f.takes):
		return f.open, f.err
	case <-ctx.Done():
		return nil, errSlow
	}
}

func TestOneHarnessThatFailsOrHangsLeavesTheOthersListed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := &Lister{ctx: t.Context(), harnesses: []harness{
			&fakeHarness{label: "good", open: []node.LiveSession{{ID: "1", Name: "a\nb " + strings.Repeat("é", 500), Folder: "/w"}}},
			&fakeHarness{label: "bad", err: errUnreadable},
			&fakeHarness{label: "stuck", takes: time.Hour},
		}}
		began := time.Now()
		got, err := l.List(t.Context())
		if err != nil || len(got.Sessions) != 1 || len(got.Notes) != 2 || time.Since(began) != askFor {
			t.Fatalf("%+v %v after %v", got, err, time.Since(began))
		}
		if s := got.Sessions[0]; s.Harness != "good" || len([]rune(s.Name)) != maxText || !strings.HasPrefix(s.Name, "a b é") {
			t.Errorf("%+v", s)
		}
		if got.Notes[0].Text != errUnreadable.Error() || got.Notes[1] != (node.SessionNote{Harness: "stuck", Text: errSlow.Error()}) {
			t.Errorf("%+v", got.Notes)
		}
	})
}

func TestViewersShareOneAnswerForAShortTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &fakeHarness{label: "h", takes: time.Second, open: make([]node.LiveSession, maxOpen+5)}
		l := &Lister{ctx: t.Context(), harnesses: []harness{h}}
		gone, leave := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		wg.Go(func() {
			if _, err := l.List(gone); !errors.Is(err, context.Canceled) {
				t.Errorf("the one that left: %v", err)
			}
		})
		synctest.Wait()
		leave() // the one whose question the others wait for
		for range 20 {
			wg.Go(func() {
				if got, err := l.List(t.Context()); err != nil || len(got.Sessions) != maxOpen || len(got.Notes) != 1 {
					t.Errorf("%d sessions, %v %v", len(got.Sessions), got.Notes, err)
				}
			})
		}
		wg.Wait()
		time.Sleep(keepFor)
		if _, err := l.List(t.Context()); err != nil || h.asked.Load() != 1 {
			t.Fatalf("asked %d times, %v", h.asked.Load(), err)
		}
		time.Sleep(time.Millisecond)
		if _, err := l.List(t.Context()); err != nil || h.asked.Load() != 2 {
			t.Fatalf("asked %d times, %v", h.asked.Load(), err)
		}
	})
}

func TestAHomeWhereNothingRunsIsANoteOnlyIfNoOtherAnswers(t *testing.T) {
	answers := map[string]error{"on": nil, "off": errNotRunning, "odd": errUnreadable}
	ask := func(_ context.Context, home string) ([]node.LiveSession, error) {
		if answers[home] != nil {
			return nil, answers[home]
		}
		return []node.LiveSession{{ID: home}}, nil
	}
	for _, c := range []struct {
		homes []string
		open  int
		want  error
	}{{nil, 0, errNotInstalled}, {[]string{"off"}, 0, errNotRunning}, {[]string{"off", "on"}, 1, nil}, {[]string{"odd", "on"}, 1, errUnreadable}, {[]string{"on", "on"}, 2, nil}} {
		if open, err := each(t.Context(), c.homes, ask); len(open) != c.open || err != c.want {
			t.Errorf("%v: %d sessions, %v", c.homes, len(open), err)
		}
	}
}

func TestAProgramWhosePromptsAreNotUnderstoodGetsANote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		why := map[string]error{"odd": errors.New("invalid character 's' of a secret"), "off": errNotRunning, "slow": errSlow, "good": nil}
		l := &Lister{ctx: t.Context(), unwatched: func() map[string]error { return why },
			harnesses: []harness{&fakeHarness{label: "good"}, &fakeHarness{label: "off"}, &fakeHarness{label: "odd"}, &fakeHarness{label: "slow"}}}
		got, err := l.List(t.Context())
		const only = "permission prompts can be answered only in the session: "
		if want := []node.SessionNote{{Harness: "odd", Text: only + errUnreadable.Error()}, {Harness: "slow", Text: only + errSlow.Error()}}; err != nil || !slices.Equal(got.Notes, want) {
			t.Fatalf("%+v %v", got.Notes, err)
		}
	})
}
