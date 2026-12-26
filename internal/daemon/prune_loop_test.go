package daemon

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

// A daemon that runs for weeks takes old text away by itself: once an hour, and
// within a minute when a read met a text whose time is over.
func TestARunningDaemonDeletesOldTextHourlyAndSoonAfterAReadMetIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		st, err := store.OpenTest(filepath.Join(t.TempDir(), "a2p2.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		kb := make([]byte, core.PrivateKeySize)
		kb[0], kb[32], kb[len(kb)-1] = 3, 3, 1
		key, err := core.NewPrivateKey(kb)
		if err != nil {
			t.Fatal(err)
		}
		var later atomic.Int64
		m := node.NewMachine(st, key, node.MachineOpts{Now: func() time.Time { return time.Now().Add(time.Duration(later.Load())) }})
		rooms, err := node.OpenRooms(ctx, m)
		if err != nil {
			t.Fatal(err)
		}
		s, err := node.OpenSurface(ctx, m, rooms, node.SurfaceOpts{Name: "solo"})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		room, err := s.CreateRoom(ctx, "team")
		if err != nil {
			t.Fatal(err)
		}
		register := func(label string) string {
			a, err := s.Register(ctx, "test", label, "/w/"+label)
			if err != nil {
				t.Fatal(err)
			}
			return a.ID
		}
		ann, bob := register("ann"), register("bob")
		send := func(text string) string {
			sent, err := s.Send(ctx, node.SendInput{Agent: ann, Room: room.ID, Text: text})
			if err != nil {
				t.Fatal(err)
			}
			return sent.ID
		}
		hasText := func(id string) (has bool) {
			if err := st.View(ctx, func(rd *store.Reader) error {
				h, _, err := rd.Record(room.ID, id)
				has = err == nil && h.Record != nil && h.Record.Body() != nil
				return err
			}); err != nil {
				t.Fatal(err)
			}
			return has
		}

		looped := make(chan struct{})
		run, stop := context.WithCancel(ctx)
		go func() { defer close(looped); prune(run, m, t.TempDir()) }()
		defer func() { stop(); <-looped }()

		old := send("old")
		later.Add(int64(store.Retention + time.Hour))
		time.Sleep(time.Hour + time.Second)
		synctest.Wait()
		if hasText(old) {
			t.Fatal("an hour later the old text is still there")
		}

		second := send("second")
		later.Add(int64(store.Retention + time.Hour))
		if _, err := s.Inbox(ctx, bob, "", node.InboxOpts{}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute + time.Second)
		synctest.Wait()
		if hasText(second) {
			t.Fatal("a read met an expired text, and a minute later it is still there")
		}
	})
}
