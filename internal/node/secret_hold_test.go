package node

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/store"
	"github.com/wallter/a2p2/internal/wire"
)

func heldDraft(room string, data []byte, to ...string) Draft {
	id := strings.Repeat("ab", core.SecretIDHexLen/2)
	return Draft{Room: room, Agent: "alice", Text: "a secret is on its way", Secret: id,
		Hold: &SecretHold{Data: data, Allowed: to, TTL: time.Hour}}
}

func TestASecretIsHeldBeforeItsCarryingRecordIsStoredAndServedAtOnce(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	a.tick()
	var woke atomic.Int32
	a.m.secretWake = func(string) { woke.Add(1) }
	var inHook int
	a.m.testHook = func(p string) error {
		if p != "secret:held" {
			return nil
		}
		inHook++
		held := a.m.secrets.List(a.m.now())
		if len(held) != 1 {
			t.Errorf("%d entries held before the record is stored", len(held))
			return nil
		}
		if woke.Load() != 0 {
			t.Error("delivery woke before the record was stored")
		}
		return nil
	}
	d := heldDraft(room, []byte("hunter2"), b.id)
	s, err := a.m.Send(context.Background(), d)
	a.m.testHook = nil
	if err != nil || inHook != 1 {
		t.Fatalf("send: %v, hook ran %d times", err, inHook)
	}
	if woke.Load() != 1 {
		t.Fatalf("delivery woke %d times after the commit", woke.Load())
	}
	data, _, err := ms.servers[a.id].ServeSecretGet(context.Background(), b.id, room, s.ID, d.Secret)
	if err != nil || string(data) != "hunter2" {
		t.Fatalf("a GET right after the send: %q %v", data, err)
	}
}

func TestASendThatFailsAfterTheHoldDropsTheSecret(t *testing.T) {
	t.Parallel()
	ns, _ := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	a.tick()
	boom := errors.New("store failed")
	var msg string
	a.m.testHook = func(p string) error {
		if p == "secret:held" {
			for _, e := range a.m.secrets.List(a.m.now()) {
				msg = e.Key.Msg
			}
			return boom
		}
		return nil
	}
	_, err := a.m.Send(context.Background(), heldDraft(room, []byte("hunter2"), b.id))
	a.m.testHook = nil
	if !errors.Is(err, boom) || msg == "" {
		t.Fatalf("send: %v, message %q", err, msg)
	}
	var found bool
	if err := a.m.st.View(context.Background(), func(rd *store.Reader) (err error) {
		_, found, err = rd.Record(room, msg)
		return err
	}); err != nil || found {
		t.Fatalf("the record of the failed publication is stored: %v %v", found, err)
	}
	if got := a.m.secrets.List(a.m.now()); len(got) != 0 {
		t.Fatalf("%d secrets still held after the failed send", len(got))
	}
}

func TestAHeldSendRefusedByTheStoreLeavesNoRecordAndNoSecret(t *testing.T) {
	t.Parallel()
	ns, _ := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	a.tick()
	big := make([]byte, wire.SecretMaxBytes+1)
	if _, err := a.m.Send(context.Background(), heldDraft(room, big, b.id)); !errors.Is(err, errSecretTooLarge) {
		t.Fatalf("an oversize secret: %v", err)
	}
	if _, err := a.m.Send(context.Background(), heldDraft(room, nil, b.id)); !errors.Is(err, errSecretEmpty) {
		t.Fatalf("an empty secret: %v", err)
	}
	if got := a.m.secrets.List(a.m.now()); len(got) != 0 {
		t.Fatalf("%d secrets held after refused sends", len(got))
	}
}

func TestASecretSendIsRefusedWhenSecretsAreOff(t *testing.T) {
	t.Parallel()
	ns, _ := secretsNet(t, map[string]bool{"b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	a.tick()
	if _, err := a.m.Send(context.Background(), heldDraft(room, []byte("x"), b.id)); err == nil {
		t.Fatal("sent with secrets off")
	}
}
