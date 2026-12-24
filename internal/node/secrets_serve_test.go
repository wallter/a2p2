package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

func secretNet(t *testing.T) (a, b *fnode, room, msg, id string) {
	t.Helper()
	ns := filesNet(t, "a", "b")
	a, b = ns[0], ns[1]
	for _, n := range ns {
		n.m.secretsOn, n.m.secrets = true, newSecretRAM()
	}
	room = fileRoom(t, a, b)
	id = strings.Repeat("ab", core.SecretIDHexLen/2)
	a.tick()
	s, err := a.m.Send(context.Background(), Draft{Room: room, Agent: "alice", Text: "a secret is on its way", Secret: id})
	if err != nil {
		t.Fatal(err)
	}
	b.pullAll(room, a)
	return a, b, room, s.ID, id
}

func TestAMemberRemovedWhileASecretGetWaitsReleasesNothing(t *testing.T) {
	t.Parallel()
	a, b, room, msg, id := secretNet(t)
	if err := a.m.HoldSecret(room, msg, id, []string{b.id}, []byte("pw"), time.Hour); err != nil {
		t.Fatal(err)
	}
	srv := NewSecretServer(a.r)
	if data, _, err := srv.ServeSecretGet(context.Background(), b.id, room, msg, id); err != nil || string(data) != "pw" {
		t.Fatalf("before the removal: %q %v", data, err)
	}
	fired := false
	a.r.m.testHook = func(p string) error {
		if p == "files:view" && !fired {
			fired = true
			a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
		}
		return nil
	}
	defer func() { a.r.m.testHook = nil }()
	data, _, err := srv.ServeSecretGet(context.Background(), b.id, room, msg, id)
	var pe *wire.PullError
	if !fired || len(data) != 0 || !errors.As(err, &pe) || pe.Status != 403 {
		t.Fatalf("removed in flight: fired %v, %q, %v", fired, data, err)
	}
}

func TestARecipientRemovedWhileASecretPutWaitsStoresNothing(t *testing.T) {
	t.Parallel()
	a, b, room, msg, id := secretNet(t)
	srv := NewSecretServer(b.r)
	fired := false
	b.r.m.testHook = func(p string) error {
		if p == "files:view" && !fired {
			fired = true
			a.change(room, Change{Kind: core.EntryRemove, Target: b.id})
			b.pull(room, a.lnode)
		}
		return nil
	}
	defer func() { b.r.m.testHook = nil }()
	err := srv.ServeSecretPut(context.Background(), a.id, room, msg, id, []byte("pw"), time.Hour)
	if !fired || !errors.Is(err, wire.ErrNotHeldFile) {
		t.Fatalf("removed in flight: fired %v, %v", fired, err)
	}
	if b.m.secrets.Holds(room, msg) {
		t.Fatal("stored a secret after the removal")
	}
}

func TestASecretPutRacingLeaveStoresNothing(t *testing.T) {
	t.Parallel()
	a, b, room, msg, id := secretNet(t)
	srv := NewSecretServer(b.r)
	fired := false
	b.r.m.testHook = func(p string) error {
		if p == "secrets:put_admit" && !fired {
			fired = true
			if err := b.r.Leave(context.Background(), room); err != nil {
				t.Errorf("leave during put: %v", err)
			}
		}
		return nil
	}
	defer func() { b.r.m.testHook = nil }()
	err := srv.ServeSecretPut(context.Background(), a.id, room, msg, id, []byte("pw"), time.Hour)
	if !fired || !errors.Is(err, wire.ErrNotHeldFile) {
		t.Fatalf("leave in flight: fired=%v err=%v", fired, err)
	}
	if b.m.secrets.Holds(room, msg) {
		t.Fatal("stored a secret after leaving the room")
	}
}
