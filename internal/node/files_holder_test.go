package node

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/core"
)

// Requirements: L1
func TestHolderDelayCapsTheOriginalDownloadAndTheNextOneTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, room, shas, _ := slowFile(t, "later")
		peer, msg := b.authorOf(t), b.msgOf(t, room, shas[0])
		b.f.busyRetry = core.HolderDelayMax / 2
		ctx, cancel := context.WithTimeout(t.Context(), core.DownloadLife)
		defer cancel()
		var asks []time.Time
		b.f.t = &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*FileReply, error) {
			asks = append(asks, time.Now())
			if len(asks) == 1 {
				return &FileReply{Status: 503, RetryAfter: 24 * time.Hour}, nil
			}
			return &FileReply{Status: 404}, nil
		}}
		done := make(chan error, 1)
		go func() {
			_, err := b.f.downloadInTurn(ctx, room, msg, shas[0], []string{peer})
			done <- err
		}()
		synctest.Wait()
		if d := b.f.delayOf(peer); d != core.HolderDelayMax {
			t.Fatalf("shared delay %s", d)
		}
		if err := <-done; !errors.Is(err, errNoHolder) || len(asks) != 2 || asks[1].Sub(asks[0]) != core.HolderDelayMax {
			t.Fatalf("original download asked at %v, ended with %v", asks, err)
		}
	})
}

// Requirements: L1
func TestBusyHereTakesPriorityOverASkippedHolderAndAFailure(t *testing.T) {
	b, room, shas, _ := slowFile(t, "order")
	peer, msg := b.authorOf(t), b.msgOf(t, room, shas[0])
	b.f.t = &scriptLink{FileTransport: b.f.t, answer: func(context.Context, string) (*FileReply, error) {
		return nil, errUnreachable
	}}
	b.f.delay("later", time.Minute)
	release, err := b.f.tr.take("busy", dirIn)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, order := range [][]string{
		{"later", "busy", peer}, {peer, "later", "busy"}, {"busy", peer, "later"},
	} {
		if _, err := b.f.download(t.Context(), room, msg, shas[0], order); !busyHere(err) {
			t.Errorf("%v gave %v, want a busy slot here", order, err)
		}
	}
}
