package store

import (
	"strings"
	"testing"
)

func FuzzFileURI(f *testing.F) {
	f.Add("/tmp/a2p2.db")
	f.Add("/tmp/dir?mode=ro#frag/a2p2.db")
	f.Add("/tmp/a%20b%00c/a2p2.db")
	f.Add(`C:\Users\name\a2p2.db`)
	f.Add("relative/a2p2.db")
	f.Fuzz(func(t *testing.T, path string) {
		u := fileURI(path)
		if !strings.HasPrefix(u, "file:") {
			t.Fatalf("fileURI(%q) = %q missing file: prefix", path, u)
		}
		if strings.ContainsAny(u, "?#\x00") {
			t.Fatalf("fileURI(%q) = %q contains unescaped URI delimiter", path, u)
		}
		_, _ = misplacedPath(path)
	})
}
