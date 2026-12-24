package peer

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

type versionH struct {
	countH
	told     atomic.Value
	stranger string
}

func (h *versionH) SharesRoom(key string) bool { return key != h.stranger }

func (h *versionH) OtherVersion(from string) { h.told.Store(from) }

func TestAPullOfAnotherWireVersionIsNotedOnBothSidesUntilOneWorks(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "a", true), newPM(t, "b", true)
	h := &versionH{}
	b.book.Replace(a.node(), []string{serve(t, a.id, h, nil)}, time.Now())
	q := opening()

	b.cl.path = "/p/v4/pull"
	var pe *node.PullError
	if _, err := b.cl.Pull(bg, a.node(), q); !errors.As(err, &pe) || pe.Status != 404 {
		t.Fatalf("a pull of version 4: %v", err)
	}
	if got, _ := h.told.Load().(string); got != b.node() || !b.book.HasOtherVersion(a.node()) {
		t.Fatalf("the listener was told %q, the caller noted %v", got, b.book.HasOtherVersion(a.node()))
	}

	b.cl.path = pathPullV3
	if _, err := b.cl.Pull(bg, a.node(), q); err != nil && !errors.As(err, &pe) {
		t.Fatal(err)
	}
	if b.book.HasOtherVersion(a.node()) {
		t.Fatal("the note stays after an answer to this version")
	}
}

func TestAStrangersPullOfAnotherWireVersionIsNotNoted(t *testing.T) {
	t.Parallel()
	a, c := newPM(t, "a", true), newPM(t, "c", true)
	h := &versionH{stranger: c.node()}
	c.book.Replace(a.node(), []string{serve(t, a.id, h, nil)}, time.Now())
	c.cl.path = "/p/v4/pull"
	var pe *node.PullError
	if _, err := c.cl.Pull(bg, a.node(), opening()); !errors.As(err, &pe) || pe.Status != 404 {
		t.Fatalf("a stranger's pull of version 4: %v", err)
	}
	if h.told.Load() != nil {
		t.Fatal("a stranger's request left a note")
	}
}
