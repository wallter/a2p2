//go:build unix

package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestAHomeUnderADirectoryOthersCanChangeIsRefused(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("as root every directory is root's")
	}
	shared := filepath.Join(reachableTemp(t), "shared")
	if err := os.Mkdir(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o777); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(shared, "team", ".a2p2")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]func(string) error{"CheckHome": CheckHome, "PrepareHome": PrepareHome} {
		err := f(home)
		if err == nil || !strings.Contains(err.Error(), shared) || !strings.Contains(err.Error(), "other users") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestAHomeUnderAStickyOrOwnGroupDirectoryWorks(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("as root every directory is root's")
	}
	base := reachableTemp(t)
	sticky := filepath.Join(base, "tmp")
	own := filepath.Join(sticky, "group")
	if err := os.MkdirAll(own, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sticky, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(own, -1, os.Getgid()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(own, 0o770); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(own, ".a2p2")
	if err := PrepareHome(home); err != nil {
		t.Fatalf("a home under a directory its own group can change: %v", err)
	}
	if w := HomeWarnings(home); ownPrivateGroup() != (len(w) == 0) {
		t.Fatalf("private group %v, warnings %q", ownPrivateGroup(), w)
	}
	if err := os.Chmod(own, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := PrepareHome(home); err != nil {
		t.Fatalf("under a sticky directory: %v", err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(own, link); err != nil {
		t.Fatal(err)
	}
	if err := CheckHome(filepath.Join(link, ".a2p2")); err != nil {
		t.Fatalf("through a link: %v", err)
	}
	rel := filepath.Join(base, "rel")
	if err := os.Symlink("tmp/./x/../group", rel); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(sticky, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CheckHome(filepath.Join(rel, ".a2p2")); err != nil {
		t.Fatalf("through a relative link: %v", err)
	}
}

func TestAHomeReachedThroughALinkIntoASharedDirectoryIsRefused(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("as root every directory is root's")
	}
	mkdir := func(p string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, at string) {
		t.Helper()
		if err := os.Symlink(target, at); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("the link's target is under a shared directory", func(t *testing.T) {

		base := reachableTemp(t)
		mkdir(filepath.Join(base, "shared", "x", ".a2p2"), 0o700)
		mkdir(filepath.Join(base, "shared"), 0o777)
		mkdir(filepath.Join(base, "mine"), 0o700)
		link(filepath.Join(base, "shared", "x"), filepath.Join(base, "mine", "work"))
		home := filepath.Join(base, "mine", "work", ".a2p2")
		if err := CheckHome(home); err == nil || !strings.Contains(err.Error(), "shared") {
			t.Fatalf("CheckHome: %v", err)
		}
	})
	t.Run("a link in a chain is held by a shared directory", func(t *testing.T) {

		base := reachableTemp(t)
		mkdir(filepath.Join(base, "c", "d", ".a2p2"), 0o700)
		mkdir(filepath.Join(base, "b"), 0o777)
		mkdir(filepath.Join(base, "a"), 0o700)
		link(filepath.Join(base, "c", "d"), filepath.Join(base, "b", "l2"))
		link(filepath.Join(base, "b", "l2"), filepath.Join(base, "a", "l1"))
		home := filepath.Join(base, "a", "l1", ".a2p2")
		err := CheckHome(home)
		if err == nil || !strings.Contains(err.Error(), filepath.Join("b")+",") {
			t.Fatalf("CheckHome: %v", err)
		}

		if err := os.Chmod(filepath.Join(base, "b"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := CheckHome(home); err != nil {
			t.Fatalf("a private chain: %v", err)
		}
	})
	t.Run("a '..' after a link leads into a shared directory", func(t *testing.T) {

		base := reachableTemp(t)
		mkdir(filepath.Join(base, "shared", "x", "sub"), 0o700)
		mkdir(filepath.Join(base, "shared", "x", ".a2p2"), 0o700)
		mkdir(filepath.Join(base, "shared"), 0o777)
		mkdir(filepath.Join(base, "mine"), 0o700)
		link(filepath.Join(base, "shared", "x", "sub"), filepath.Join(base, "mine", "l"))
		home := filepath.Join(base, "mine", "l") + "/../.a2p2"
		if err := CheckHome(home); err == nil || !strings.Contains(err.Error(), "shared") {
			t.Fatalf("CheckHome: %v", err)
		}

		t.Chdir(base)
		if err := CheckHome("mine/l/../.a2p2"); err == nil || !strings.Contains(err.Error(), "shared") {
			t.Fatalf("CheckHome, relative: %v", err)
		}

		if err := os.Chmod(filepath.Join(base, "shared"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := CheckHome(home); err != nil {
			t.Fatalf("a private target: %v", err)
		}
	})
}

func reachableTemp(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2r")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestALoopOfLinksAboveTheHomeIsRefused(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	if err := os.Symlink(filepath.Join(base, "y"), filepath.Join(base, "x")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "x"), filepath.Join(base, "y")); err != nil {
		t.Fatal(err)
	}
	if err := CheckHome(filepath.Join(base, "x", ".a2p2")); err == nil {
		t.Fatal("a home under a loop of links was accepted")
	}
}

type fakeDir struct {
	mode     os.FileMode
	uid, gid uint32
}

func (f fakeDir) Name() string       { return "d" }
func (f fakeDir) Size() int64        { return 0 }
func (f fakeDir) Mode() os.FileMode  { return f.mode | os.ModeDir }
func (f fakeDir) ModTime() time.Time { return time.Time{} }
func (f fakeDir) IsDir() bool        { return true }
func (f fakeDir) Sys() any           { return &syscall.Stat_t{Uid: f.uid, Gid: f.gid} }

func TestADirectoryAboveTheHomeIsRefusedOnlyWhereAnotherUserCanReplaceIt(t *testing.T) {
	t.Parallel()
	const me, mine, team, other = 501, 20, 30, 40
	for _, tc := range []struct {
		name    string
		dir     fakeDir
		private bool
		refuse  bool
		warn    bool
	}{
		{"mine, 0755", fakeDir{0o755, me, mine}, false, false, false},
		{"root's, 0755", fakeDir{0o755, 0, other}, false, false, false},
		{"another user's", fakeDir{0o755, 502, mine}, false, true, false},
		{"0777 without the sticky bit", fakeDir{0o777, me, mine}, false, true, false},
		{"0777 with the sticky bit", fakeDir{0o777 | os.ModeSticky, 0, 0}, false, false, false},
		{"my primary group's, shared (staff)", fakeDir{0o775, me, mine}, false, false, true},
		{"my primary group's, private", fakeDir{0o775, me, mine}, true, false, false},
		{"a supplementary group of mine", fakeDir{0o775, me, team}, true, false, true},
		{"a group I am not in", fakeDir{0o775, 0, other}, false, true, false},
	} {
		w := &walk{home: "/h", uid: me, gid: mine, groups: []int{team}, groupOK: tc.private}
		err := w.check("/d", tc.dir)
		if (err != nil) != tc.refuse || (len(w.warns) > 0) != tc.warn {
			t.Errorf("%s: err %v, warnings %q", tc.name, err, w.warns)
		}
	}
}

func TestADirectoryAboveTheHomeCountsOnlyIfAnotherUserCanReachIt(t *testing.T) {
	t.Parallel()
	const me, mine, team, other = 501, 20, 30, 40
	open := step{perm: 0o755, gid: mine}
	for _, tc := range []struct {
		name   string
		chain  []step
		dir    fakeDir
		refuse bool
		warn   bool
	}{
		{"0777 under a 0700 directory of mine", []step{open, {perm: 0o700, gid: mine}}, fakeDir{0o777, me, mine}, false, false},
		{"0777 under a 0711 directory of mine", []step{open, {perm: 0o711, gid: mine}}, fakeDir{0o777, me, mine}, true, false},
		{"0777 under 0755 directories", []step{open, open}, fakeDir{0o777, me, mine}, true, false},
		{"0777 under 0710 of its own group", []step{{perm: 0o710, gid: team}}, fakeDir{0o777, me, team}, false, true},
		{"0777 under 0710 of another group", []step{{perm: 0o710, gid: other}}, fakeDir{0o777, me, team}, true, false},
		{"0775 of a group I am not in, under 0701 of that group", []step{{perm: 0o701, gid: other}}, fakeDir{0o775, 0, other}, false, false},
		{"0775 of a group I am not in, under 0750 of that group", []step{{perm: 0o750, gid: other}}, fakeDir{0o775, 0, other}, true, false},
		{"another user's, under a 0700 directory of mine", []step{{perm: 0o700, gid: mine}}, fakeDir{0o755, 502, mine}, false, false},
		{"another user's, under 0755", []step{open}, fakeDir{0o755, 502, mine}, true, false},
		{"another user's, under another user's 0700", []step{{perm: 0o700, gid: other, foreign: true}}, fakeDir{0o755, 502, mine}, true, false},
	} {
		w := &walk{home: "/h", uid: me, gid: mine, groups: []int{team}, groupOK: false, chain: tc.chain}
		err := w.check("/d", tc.dir)
		if (err != nil) != tc.refuse || (len(w.warns) > 0) != tc.warn {
			t.Errorf("%s: err %v, warnings %q", tc.name, err, w.warns)
		}
	}
}
