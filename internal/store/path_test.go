package store

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestAStoreUnderADirectoryNamedWithURICharactersIsOpenedAtItsPath(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, name := range []string{"a#b", "a?b", "a b", "a%23b", "a%b", "a?_txlock=deferred#c", "é:ü&x=1", "é ü&x=1"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if runtime.GOOS == "windows" && strings.ContainsAny(name, `?:`) {
				t.Skip("not a file name on Windows")
			}
			parent := t.TempDir()
			dir := filepath.Join(parent, name)
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "a2p2.db")
			st, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			addrs := []PeerAddr{{Addr: "192.0.2.1:7423", Source: "test"}}
			if err := st.SetPeerAddrs(ctx, "n_peer", addrs); err != nil {
				t.Fatal(err)
			}
			var lock string
			if err := st.db.QueryRow(`PRAGMA journal_mode`).Scan(&lock); err != nil || lock != "wal" {
				t.Fatalf("journal mode %q, %v", lock, err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			if fi, err := os.Stat(path); err != nil || fi.Size() == 0 {
				t.Fatalf("no database at %s: %v", path, err)
			}
			if es, _ := os.ReadDir(parent); len(es) != 1 {
				var names []string
				for _, e := range es {
					names = append(names, e.Name())
				}
				t.Fatalf("beside the directory: %v (a database opened elsewhere)", names)
			}
			st, err = Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			got, err := st.PeerAddrs(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(got, func(a PeerAddr) bool { return a.Addr == addrs[0].Addr }) {
				t.Fatalf("read back %+v", got)
			}
		})
	}
}

func TestTheDatabaseURIEscapesThePath(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"/home/a#b/a2p2.db": "file:///home/a%23b/a2p2.db",
		"/x?y/a 1%":         "file:///x%3Fy/a%201%25",
		"//net/a2p2.db":     "file:////net/a2p2.db",
		"rel/a2p2.db":       "file:rel/a2p2.db",
	} {
		if got := fileURI(in); got != want {
			t.Errorf("fileURI(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTheDatabaseURIOfAWindowsPath(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "windows" {
		t.Skip("drive letters and UNC paths are Windows paths")
	}
	for in, want := range map[string]string{
		`C:\Users\name\.a2p2\a2p2.db`:     "file:///C:/Users/name/.a2p2/a2p2.db",
		`C:\Users\a b\.a2p2\a2p2.db`:      "file:///C:/Users/a%20b/.a2p2/a2p2.db",
		`C:\Users\a#b\.a2p2\a2p2.db`:      "file:///C:/Users/a%23b/.a2p2/a2p2.db",
		`C:\Users\é\.a2p2\a2p2.db`:        "file:///C:/Users/%C3%A9/.a2p2/a2p2.db",
		`\\server\share\.a2p2\a2p2.db`:    "file:////server/share/.a2p2/a2p2.db",
		`\\server\share name\a#b\a2p2.db`: "file:////server/share%20name/a%23b/a2p2.db",
		`.a2p2\a2p2.db`:                   "file:.a2p2/a2p2.db",
	} {
		if got := fileURI(in); got != want {
			t.Errorf("fileURI(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAStoreAtARelativePathIsOpenedThere(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Mkdir("home #1", 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := Open(filepath.Join("home #1", "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	if _, err := os.Stat(filepath.Join(dir, "home #1", "a2p2.db")); err != nil {
		t.Fatal(err)
	}
}
