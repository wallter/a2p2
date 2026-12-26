package peer

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

type joinAnswer struct {
	countH
	body []byte
	got  chan struct{}
}

func (h *joinAnswer) Handle(context.Context, *core.PublicKey, string, []byte) wire.JoinReply {
	h.got <- struct{}{}
	return wire.JoinReply{Status: http.StatusOK, Body: h.body}
}

// slowTo forwards to target and begins only after wait, so that a connection
// made to target directly is always the first one.
func slowTo(t *testing.T, target string, wait time.Duration) string {
	t.Helper()
	release := make(chan struct{})
	timer := time.AfterFunc(wait, func() { close(release) })
	t.Cleanup(func() {
		if timer.Stop() {
			close(release) // so that no connection stays waiting
		}
	})
	return gatedForwardListener(t, target, new(atomic.Int32), release)
}

func TestAnOversizeJoinAnswerIsRefusedAndNoOtherAddressOfTheAdminIsAsked(t *testing.T) {
	t.Parallel()
	admin, joiner := newID(t), newID(t)
	big := &joinAnswer{body: make([]byte, maxJoinV3Resp+1), got: make(chan struct{}, 4)}
	other := &joinAnswer{body: []byte("{}"), got: make(chan struct{}, 4)}
	addrs := []string{serve(t, admin, big, nil), slowTo(t, serve(t, admin, other, nil), time.Second)}
	_, err := NewJoinClient(joiner).Join(bg, addrs, func(string) error { return nil }, []byte("{}"))
	if !errors.Is(err, errJoinRespTooLarge) {
		t.Fatalf("join: %v", err)
	}
	if len(big.got) != 1 {
		t.Fatalf("the answering address was asked %d times", len(big.got))
	}
	select {
	case <-other.got:
		t.Error("another address of the same machine was asked after its answer was refused")
	default:
	}
}
