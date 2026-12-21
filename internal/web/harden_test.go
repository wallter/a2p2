package web

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestGuardRejectsCrossSchemeAndPathOrigin(t *testing.T) {
	sv := &server{}
	h := sv.guard(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for _, tc := range []struct {
		origin string
		want   int
	}{
		{"", http.StatusOK},
		{"http://127.0.0.1:8080", http.StatusOK},
		{"https://127.0.0.1:8080", http.StatusForbidden},
		{"http://127.0.0.1:8080/evil", http.StatusForbidden},
		{"http://evil.example:8080", http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/state", nil)
		req.Host = "127.0.0.1:8080"
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("origin=%q: status=%d want=%d", tc.origin, rec.Code, tc.want)
		}
	}
}

func TestSnapshotHonorsCanceledContext(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "blob.bin")
	payload := []byte("hello world snapshot payload")
	if err := os.WriteFile(src, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha512.Sum384(payload)
	sha := hex.EncodeToString(sum[:])

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sv := &server{}
	f, n, ok := sv.snapshot(ctx, src, int64(len(payload)), sha, func() (*os.File, error) {
		return os.CreateTemp(dir, "snap-*")
	})
	if ok || f != nil || n != 0 {
		if f != nil {
			f.Close()
		}
		t.Fatalf("canceled snapshot must fail cleanly, got ok=%v n=%d", ok, n)
	}
	// Verify no leaked temp file remained.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected canceled snapshot to clean up temp file, dir entries=%d", len(entries))
	}

	// Verify snapshotLimited semaphore blocks 5th waiter, honors cancel, and releases cleanly.
	svSem := &server{snapSem: make(chan struct{}, maxSnapshots)}
	for i := 0; i < maxSnapshots; i++ {
		svSem.snapSem <- struct{}{}
	}
	waitCtx, waitCancel := context.WithCancel(context.Background())
	waitCancel()
	if f2, _, ok2 := svSem.snapshotLimited(waitCtx, src, int64(len(payload)), sha, func() (*os.File, error) {
		return os.CreateTemp(dir, "snap-*")
	}); ok2 || f2 != nil {
		if f2 != nil {
			f2.Close()
		}
		t.Fatal("canceled waiter on full snapshot semaphore must fail immediately")
	}
	<-svSem.snapSem
	f3, n3, ok3 := svSem.snapshotLimited(context.Background(), src, int64(len(payload)), sha, func() (*os.File, error) {
		return os.CreateTemp(dir, "snap-*")
	})
	if !ok3 || f3 == nil || n3 != int64(len(payload)) {
		t.Fatalf("expected snapshotLimited to succeed once slot freed, got ok=%v n=%d", ok3, n3)
	}
	name3 := f3.Name()
	f3.Close()
	os.Remove(name3)
}
