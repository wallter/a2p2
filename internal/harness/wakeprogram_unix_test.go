//go:build unix

package harness

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
)

func TestWakeAdapterDeadline(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "adapter")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec sleep 20\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	err := runWake(t.Context(), 100*time.Millisecond, io.Discard, path, WakePrompt)
	if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, new(*localapi.Error)) {
		t.Fatalf("want an uncertain wake for the deadline, got %v", err)
	}
}
