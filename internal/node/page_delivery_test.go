package node

import (
	"context"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestPageDeliveryDistinguishesSavedReadAndHandled(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	ctx := context.Background()
	bob := e.agent("bob")
	id := e.send(SendInput{Agent: e.s.HumanID(), Text: "Please check", To: []string{bob}}).ID
	check := func(want string) {
		t.Helper()
		states, err := e.s.PageDelivery(ctx, e.s.LocalRoom())
		if err != nil || states[id] != want {
			t.Fatalf("delivery = %v, %v, want %s", states, err, want)
		}
	}
	check("saved")
	entries := e.read(bob)
	if len(entries) != 1 {
		t.Fatal(entries)
	}
	check("read")
	if _, err := e.s.Ack(ctx, bob, id, entries[0].Version); err != nil {
		t.Fatal(err)
	}
	check("handled")
}

func TestPageDeliveryNeedsAPeerReportForCopied(t *testing.T) {
	t.Parallel()
	a, b, _, room := pairWithHistory(t)
	id := a.send(room, "alice", "hello")
	check := func(want string) {
		t.Helper()
		err := a.st.View(context.Background(), func(rd *store.Reader) error {
			states, err := rd.RecentDelivery(room, a.id, "alice")
			if err == nil && states[id] != want {
				t.Errorf("got %v, want %s", states, want)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	check("saved")
	b.mustPull(room, a, PullOpts{})
	b.mustPull(room, a, PullOpts{})
	check("copied")
}
