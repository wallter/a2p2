package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// What a person reads of a computer that cannot be used says what is known, and
// guesses only at the rest.
func TestAComputerThatDoesNotAnswerIsDescribedByWhatIsKnownOfIt(t *testing.T) {
	id, never := fullID("a"), 0*time.Second
	const off, on, allow = "switched off or not connected", "passed at ", "terminal: a2p2 allow remote"
	for _, c := range []struct {
		name   string
		before func(Request) (Reply, error) // its last answer, an hour ago
		heard  time.Duration                // since its last message
		silent string                       // what status says of it
		has    []string
		not    []string
	}{
		{"nothing known", nil, never, "", []string{off, "only connects out"}, []string{on, "last answered", "came at"}},
		{"off, never answered", nil, time.Hour, "", []string{off, "came at"}, []string{on, "only connects out", "older than", "last answered"}},
		{"off, was allowed", says(`"see"`), time.Hour, "", []string{off, "It allowed this computer when it last answered, at "}, []string{on, "older than", allow}},
		{"off, was refused", refuses, time.Hour, "", []string{off, "It did not allow this computer when it last answered"}, []string{on, "older than"}},
		{"off, was too old", tooOld, time.Hour, "", []string{off, "too old"}, []string{on}},
		{"on, never answered", nil, time.Minute, "", []string{on, "older than v0.23.0", allow}, []string{off, "last answered"}},
		{"on, was allowed", says(`"see"`), time.Minute, "", []string{on, "allowed this computer when it last answered, at ", "has ended", allow}, []string{off, "older than"}},
		{"on, was too old", tooOld, time.Minute, "", []string{"needs a2p2 v0.23.0 or newer"}, []string{off}},
		{"just stopped, was allowed", says(`"see"`), time.Minute, "anna does not answer at 192.0.2.1:7443.", []string{"anna does not answer at 192.0.2.1:7443. It allowed this computer"},
			[]string{on, off, "has ended", allow}},
	} {
		synctest.Test(t, func(t *testing.T) {
			link := &farAway{answer: map[string]func(Request) (Reply, error){id: c.before}}
			cs := NewComputers(t.Context(), link, func() []Known { return []Known{{id, "anna"}} })
			cs.Heard = func(string) time.Time {
				if c.heard == never {
					return time.Time{}
				}
				return time.Now().Add(-c.heard)
			}
			cs.Silent = func(string) string { return c.silent }
			cs.List(t.Context(), false)
			time.Sleep(time.Hour)
			link.mu.Lock()
			link.answer[id] = nil
			link.mu.Unlock()
			cs.List(t.Context(), true)
			time.Sleep(10 * time.Second)
			got := cs.computer(Known{id, "anna"})
			if got.State != StateUnreachable {
				t.Fatalf("%s: %s", c.name, got.State)
			}
			for _, w := range c.has {
				if !strings.Contains(got.Why, w) {
					t.Errorf("%s: no %q in: %s", c.name, w, got.Why)
				}
			}
			for _, w := range c.not {
				if strings.Contains(got.Why, w) {
					t.Errorf("%s: %q in: %s", c.name, w, got.Why)
				}
			}
			time.Sleep(time.Minute)
		})
	}
}

// A device asks through the computer it signed in at: only the work there has
// the short limit.
func TestADeviceWaitsLongerForAnotherComputerThanForThisOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		self, far := fullID("f"), fullID("a")
		slow := func(ctx context.Context, d time.Duration) error {
			select {
			case <-time.After(d):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		link := linkFunc(func(ctx context.Context) (Reply, error) {
			if slow(ctx, 25*time.Second) != nil {
				return Reply{}, fmt.Errorf("%w: %w", ErrSlow, ErrUnreachable)
			}
			return Reply{Result: json.RawMessage(`{}`)}, nil
		})
		d := NewDoor(Host{
			Rights: func(context.Context, string) ([]Right, error) { return []Right{See}, nil },
			Handlers: map[string]Handler{"history": func(ctx context.Context, _ Ask) (Done, error) {
				return Done{Result: 1}, slow(ctx, 25*time.Second)
			}},
			Refusal: func(error) (string, bool) { return "", false },
			Note:    func(context.Context, Line) error { return nil }, Now: time.Now,
		}, Known{ID: self}, NewComputers(t.Context(), link, func() []Known { return []Known{{far, "anna"}} }))
		ask := func(ctx context.Context, computer string) (time.Duration, error) {
			began := time.Now()
			_, err := d.Do(ctx, "device", computer, Request{Op: "history"})
			return time.Since(began), err
		}
		if took, err := ask(t.Context(), far); err != nil {
			t.Errorf("the other computer: %v after %s", err, took)
		}
		if took, err := ask(t.Context(), self); err == nil || took != Timeout {
			t.Errorf("this computer: %v after %s", err, took)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		if _, err := ask(ctx, far); err == nil || err.Error() != "anna answers too slowly. Try again." {
			t.Errorf("past the limit of the caller: %v", err)
		}
	})
}

type linkFunc func(context.Context) (Reply, error)

func (f linkFunc) Call(ctx context.Context, _ string, _ Request) (Reply, error) { return f(ctx) }
