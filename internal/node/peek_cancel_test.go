package node

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/store"
)

func TestAPeekWaitCancelledAsMailArrivesLeavesTheMailUnreadAndUnshown(t *testing.T) {
	t.Parallel()
	e := newSurf(t)
	alice, bob := e.agent("alice"), e.agent("bob")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waiting := make(chan struct{}, 1)
	e.s.waiting = func() {
		select {
		case waiting <- struct{}{}:
		default:
		}
	}
	done := make(chan struct{})
	var sent Sent
	go func() {
		defer close(done)
		<-waiting
		cancel()
		sent = e.send(SendInput{Agent: alice, Text: "wake", To: []string{bob}})
	}()
	v, err := e.s.Inbox(ctx, bob, "", InboxOpts{Wait: 20 * time.Second})
	<-done
	if len(v.Entries) != 0 || err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled wait: %+v %v", v, err)
	}
	var shown map[string]string
	if err := e.st.View(context.Background(), func(rd *store.Reader) (err error) {
		shown, err = rd.Receipts("bob", sent.Room)
		return err
	}); err != nil || shown[sent.ID] != "" {
		t.Fatalf("a receipt of mail nobody was shown: %+v %v", shown, err)
	}
	e.s.waiting = nil
	if v, err = e.s.Inbox(context.Background(), bob, "", InboxOpts{}); err != nil || len(v.Entries) != 1 || v.Entries[0].ID != sent.ID {
		t.Fatalf("the mail is still unread: %+v %v", v, err)
	}
}
