//go:build linux || darwin

package localapi

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestOpenFilesReflectsLiveDescriptors(t *testing.T) {
	var lim unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &lim); err != nil {
		t.Fatal(err)
	}
	if lim.Cur == unix.RLIM_INFINITY {
		t.Skip("no finite limit")
	}
	before := openFiles()
	if before == nil {
		t.Skip("descriptor directory unavailable")
	}
	if before.Limit != lim.Cur || before.Exhausted != "" {
		t.Fatalf("before: %+v, limit %d", before, lim.Cur)
	}
	// Multiple files keep this independent of one unrelated descriptor
	// closing between the samples.
	for range 8 {
		f, err := os.Open(os.DevNull)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
	}
	after := openFiles()
	if after == nil || after.Used <= before.Used || after.Limit != lim.Cur {
		t.Fatalf("before %+v after %+v", before, after)
	}
}

func TestOpenFilesDistinguishesExhaustion(t *testing.T) {
	for err, want := range map[error]string{unix.EMFILE: "process", unix.ENFILE: "system", unix.EACCES: ""} {
		got := countOpenFiles(1024, func(path string) (*os.File, error) {
			return nil, &os.PathError{Op: "open", Path: path, Err: err}
		})
		if want == "" {
			if got != nil {
				t.Fatalf("%v: %+v", err, got)
			}
		} else if got == nil || got.Exhausted != want || got.Limit != 1024 || got.Used != 0 {
			t.Fatalf("%v: %+v", err, got)
		}
	}
}
