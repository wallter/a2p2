package peer

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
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
	room := group(t, a, b)
	refused := func(what string, status int) {
		t.Helper()
		var pe *wire.PullError
		if _, err := b.pull(room, a, node.PullOpts{}); !errors.As(err, &pe) || pe.Status != status {
			t.Fatalf("%s: %v, want %d", what, err, status)
		}
		if !a.book.HasOtherVersion(b.node()) || !b.book.HasOtherVersion(a.node()) {
			t.Fatalf("after %s the listener notes %v and the caller %v, want both", what,
				a.book.HasOtherVersion(b.node()), b.book.HasOtherVersion(a.node()))
		}
	}
	b.cl.path = "/p/v4/pull"
	refused("a pull of version 4", 404)
	b.cl.path = pathPullV3
	a.h.busy.Store(true)
	refused("a pull over the rate", 429)
	a.h.busy.Store(false)
	b.mustPull(room, a, node.PullOpts{})
	if a.book.HasOtherVersion(b.node()) || b.book.HasOtherVersion(a.node()) {
		t.Fatalf("after a pull that worked the listener notes %v and the caller %v, want neither",
			a.book.HasOtherVersion(b.node()), b.book.HasOtherVersion(a.node()))
	}
}

func TestAStrangersPullOfAnotherWireVersionIsNotNoted(t *testing.T) {
	t.Parallel()
	a, c := newPM(t, "a", true), newPM(t, "c", true)
	h := &versionH{stranger: c.node()}
	c.book.Replace(a.node(), []string{serve(t, a.id, h, nil)}, time.Now())
	c.cl.path = "/p/v4/pull"
	var pe *wire.PullError
	if _, err := c.cl.Pull(bg, a.node(), opening()); !errors.As(err, &pe) || pe.Status != 404 {
		t.Fatalf("a stranger's pull of version 4: %v", err)
	}
	if h.told.Load() != nil {
		t.Fatal("a stranger's request left a note")
	}
}
