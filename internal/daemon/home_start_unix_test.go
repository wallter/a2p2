//go:build unix

package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestAHomeUnderASharedDirectoryNoOtherUserCanReachStarts(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("as root every directory is root's")
	}
	parent := reachableTemp(t)
	private := filepath.Join(parent, "Documents")
	shared := filepath.Join(private, "programing")
	home := filepath.Join(shared, "a2p2", ".a2p2")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(private, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := PrepareHome(home); err != nil {
		t.Fatalf("under a 0777 directory no one else can reach: %v", err)
	}
	if w := HomeWarnings(home); len(w) != 0 {
		t.Fatalf("warnings: %q", w)
	}
	if err := os.Chmod(private, 0o711); err != nil {
		t.Fatal(err)
	}
	err := PrepareHome(home)
	if err == nil || !strings.Contains(err.Error(), shared+",") || !strings.Contains(err.Error(), "chmod o-w") {
		t.Fatalf("under a 0777 directory others can reach: %v", err)
	}
	if err := os.Chmod(shared, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := PrepareHome(home); err != nil {
		t.Fatalf("under a sticky directory others can reach: %v", err)
	}
}

func TestAnExistingHomeUnderAGroupWritableDirectoryStillStarts(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("as root every directory is root's")
	}
	old := privateGroup
	t.Cleanup(func() { privateGroup = old })
	privateGroup = func() bool { return false }

	m := newMachineWith(t, "a", nil)
	room := call[localapi.Room](m, "room/create", localapi.RoomReq{Room: "team"}).ID
	call[localapi.SendResp](m, "send", localapi.SendReq{Agent: m.agent("ann"), Room: room, Text: "written before the upgrade"})
	m.stop()

	parent, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2g")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(parent) })
	if err := os.Chown(parent, -1, os.Getgid()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o775); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(parent, "h")
	if err := os.Rename(m.home, home); err != nil {
		t.Fatal(err)
	}
	m.home = home
	m.start()
	raw := call[json.RawMessage](m, "history", localapi.HistoryReq{Room: room})
	if !strings.Contains(string(raw), "written before the upgrade") {
		t.Fatalf("history after the start: %s", raw)
	}
	if w := HomeWarnings(home); len(w) != 1 || !strings.Contains(w[0], parent) || !strings.Contains(w[0], "chmod g-w") {
		t.Fatalf("warnings: %q", w)
	}
	m.stop()

	if err := os.Chmod(parent, 0o777); err != nil {
		t.Fatal(err)
	}
	err = RunWith(context.Background(), home, "test", RunOpts{})
	if err == nil || !strings.Contains(err.Error(), parent) || !strings.Contains(err.Error(), "chmod o-w") {
		t.Fatalf("a start under a directory every user can change: %v", err)
	}
	if err := os.Chmod(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	m.start()
	raw = call[json.RawMessage](m, "history", localapi.HistoryReq{Room: room})
	if !strings.Contains(string(raw), "written before the upgrade") || len(HomeWarnings(home)) != 0 {
		t.Fatalf("history after the chmod: %s", raw)
	}
}
