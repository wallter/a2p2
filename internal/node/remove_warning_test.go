package node

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/display"
)

func TestRemovingTheOnlyMemberReachedLatelyIsWarnedOf(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b, net, room := pairWithHistory(t)
	c := newPNode(t, net, "c", newLNode(t, "c", a.clock))
	a.change(room, Change{Kind: core.EntryAdd, Target: c.id, Name: "cee", History: true})
	c.pin(room, a.lnode)
	c.pull(room, a.lnode)
	s, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	q, err := proposeKnown(a.r, ctx, room, Change{Kind: core.EntryRemove, Target: b.id})
	if err != nil {
		t.Fatal(err)
	}
	warning := func() string {
		t.Helper()
		v, err := s.Describe(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(v.Text, "only member") {
			t.Fatalf("the warning went into the approved text: %q", v.Text)
		}
		return v.Warning
	}
	if w := warning(); w != "" {
		t.Fatalf("warned before any exchange: %q", w)
	}
	a.mustPull(room, b, PullOpts{})
	w := warning()
	if !strings.Contains(w, Fingerprint(b.id)) || !strings.Contains(w, "bee") || !strings.Contains(w, "only member") {
		t.Fatalf("removing the only member reached: %q", w)
	}
	if !strings.Contains(w, display.Isolate("bee")) {
		t.Fatalf("the name is not isolated: %q", w)
	}
	a.mustPull(room, c, PullOpts{})
	if w := warning(); w != "" {
		t.Fatalf("warned with another member reached: %q", w)
	}
	*a.clock = a.clock.Add(ReachedFor + time.Minute)
	if w := warning(); w != "" {
		t.Fatalf("warned with no member reached lately: %q", w)
	}
	b.mustPull(room, a, PullOpts{})
	if w := warning(); w == "" {
		t.Fatal("not warned after b's request was answered")
	}
}

func TestTheOnlyReachedWarningEscapesTheNameOnceAndIsolatesIt(t *testing.T) {
	t.Parallel()
	name := "ok\u200f\u202e\x1b[2K"
	w := OnlyReachedWarning(wNode, name)
	if strings.ContainsAny(w, "\x1b\u202e\u200f") || !strings.Contains(w, Fingerprint(wNode)) {
		t.Fatalf("%q", w)
	}
	if !strings.Contains(w, display.Isolate(display.EscapeDisplay(name))) || strings.Count(w, "\u2068") != 1 {
		t.Fatalf("the name is not escaped once and isolated: %q", w)
	}
	parts := display.Isolated(w)
	if len(parts) != 3 || !parts[1].Isolated || parts[1].Text != display.EscapeDisplay(name) {
		t.Fatalf("isolated parts %+v", parts)
	}
}
