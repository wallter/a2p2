package node

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
)

func countHooks(t *testing.T, machine *Machine) map[string]int {
	t.Helper()
	n := map[string]int{}
	machine.testHook = func(p string) error { n[p]++; return nil }
	t.Cleanup(func() { machine.testHook = nil })
	return n
}

func TestAnInvalidEntryBesideAPathIsRefusedBeforeAnyPathIsOpened(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	secret := writeSource(t, "secret.txt", strings.Repeat("s", 4096))
	missing := filepath.Join(t.TempDir(), "missing.txt")
	hits := countHooks(t, a.m)
	for _, bad := range []string{KeptPrefix + strings.Repeat("0", 96), KeptPrefix + "not-a-hash", "relative.txt"} {
		paths := []string{secret, bad}
		_, err := a.askSend(room, paths...)
		var ue *UserError
		if !errors.As(err, &ue) || ue.Code != ErrorInvalid {
			t.Fatalf("%v: %v", paths, err)
		}
		if hits["files:open"] != 0 || hits["files:reserve"] != 0 {
			t.Fatalf("%v: %d paths opened, %d reservations, before the refusal", paths, hits["files:open"], hits["files:reserve"])
		}

		for _, other := range [][]string{{missing, bad}, {bad, secret}} {
			if _, err2 := a.askSend(room, other...); err2 == nil || err2.Error() != err.Error() {
				t.Fatalf("%v: %v; %v: %v", paths, err, other, err2)
			}
		}

		got := cannotAttachErr(err, paths).Error()
		want := cannotAttachErr(func() error { _, err := a.askSend(room, missing); return err }(), []string{missing}).Error()
		if got == want || strings.Contains(got, missing) {
			t.Fatalf("%v: %q, want the entry's own words, not a path's %q", paths, got, want)
		}
		delete(hits, "files:open")
		delete(hits, "files:reserve")
	}
	if n := stagingLeft(t, a); n != 0 {
		t.Fatalf("%d staged", n)
	}
	if qs, err := a.st.Requests(context.Background(), room, store.RequestPending); err != nil || len(qs) != 0 {
		t.Fatalf("requests %d %v", len(qs), err)
	}

	res, err := a.askSend(room, secret)
	if err != nil || res.State != "waiting" || len(res.Files) != 1 || res.Files[0].Size != 4096 {
		t.Fatalf("an honest send: %+v %v", res, err)
	}
}

func TestEveryRefusalBeforeCopyingTakesTheSameSteps(t *testing.T) {
	t.Parallel()
	ns := filesNet(t, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a, b)
	small := writeSource(t, "small.txt", "small")
	missing := filepath.Join(t.TempDir(), "missing.txt")
	big := filepath.Join(t.TempDir(), "big.bin")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(core.MaxFileSize + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	overBudget := writeSource(t, "over.txt", strings.Repeat("o", 3000))
	a.st.SetFileBudgets(2000, 20000)
	hits := countHooks(t, a.m)
	var words []string
	for _, paths := range [][]string{{missing, small}, {big, small}, {overBudget, small}, {small, missing}} {
		_, err := a.askSend(room, paths...)
		if err == nil {
			t.Fatalf("%v: staged", paths)
		}
		if hits["files:open"] != 2 || hits["files:reserve"] != 1 {
			t.Fatalf("%v: %d paths opened, %d budget reads, want 2 and 1", paths, hits["files:open"], hits["files:reserve"])
		}
		words = append(words, cannotAttachErr(err, paths).Error())
		delete(hits, "files:open")
		delete(hits, "files:reserve")
	}

	for i, want := range []string{"there is no such file", "larger than the limit", "not enough space for files", "there is no such file"} {
		if !strings.Contains(words[i], want) {
			t.Fatalf("send %d: %q does not say %q", i, words[i], want)
		}
	}
	if !strings.Contains(words[0], missing) || !strings.Contains(words[1], big) || !strings.Contains(words[3], missing) {
		t.Fatalf("the refusals do not name their paths: %q", words)
	}
	if n := stagingLeft(t, a); n != 0 {
		t.Fatalf("%d staged", n)
	}

	if res, err := a.askSend(room, small); err != nil || res.State != "waiting" {
		t.Fatalf("an honest send: %+v %v", res, err)
	}
}
