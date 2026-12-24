package mcpshim

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

func TestTheInboxToolSaysOnceHowManyRoomPostsExpiredUnread(t *testing.T) {
	t.Parallel()
	st, err := store.OpenTest(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Now()
	m := node.NewMachine(st, core.DeriveKey(append([]byte{5}, make([]byte, 31)...)), node.MachineOpts{Now: func() time.Time { return now }})
	rooms, err := node.OpenRooms(t.Context(), m)
	if err != nil {
		t.Fatal(err)
	}
	s, err := node.OpenSurface(t.Context(), m, rooms, node.SurfaceOpts{Name: "m"})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: localapi.Handler(s, localapi.Info{Version: "v0"})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	c := localapi.NewClient(ln.Addr().String())
	a, bob := connectAll(t, c, "alice"), newWriter(t, c, "bob")
	empty := ok(t, a, "inbox", nil)
	for range 12 {
		bob.send(localapi.SendReq{Text: "to the room"})
	}
	now = now.Add(node.RoomWideFor)
	for _, args := range []map[string]any{{"peek": true}, {"wait_seconds": 1}} {
		if s := ok(t, a, "inbox", args); strings.Contains(s, "older") {
			t.Fatal(s)
		}
	}
	if s := ok(t, a, "whoami", nil); strings.Contains(s, "older") {
		t.Fatal(s)
	}
	if s := ok(t, a, "inbox", nil); s != `{"messages":[],"older":"12 older room posts: see inbox recent"}` {
		t.Fatal(s)
	}
	if s := ok(t, a, "inbox", nil); s != empty {
		t.Fatalf("%s, want %s", s, empty)
	}
}
