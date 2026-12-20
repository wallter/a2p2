package daemon

import (
	"errors"
	"fmt"
	"testing"

	"github.com/wallter/a2p2/internal/store"
)

func TestStartupPassesOverABusyLogButAnyOtherScrubErrorStopsTheStart(t *testing.T) {
	t.Parallel()
	if err := startupScrub(nil); err != nil {
		t.Fatalf("no error: %v", err)
	}
	if err := startupScrub(fmt.Errorf("scrub: %w", store.ErrScrubIncomplete)); err != nil {
		t.Fatalf("a busy log stopped the start: %v", err)
	}
	other := errors.New("disk full")
	if err := startupScrub(other); !errors.Is(err, other) {
		t.Fatalf("another error = %v, want it returned", err)
	}
}
