package node

import (
	"bytes"
	"testing"
	"time"
)

func TestSecretRAMInvalidateIfHeldAndDropRoom(t *testing.T) {
	t.Parallel()
	ram := newSecretRAM()
	now := time.Now()
	k1 := secretKey{Room: "r_room1", Msg: "msg1", ID: "sec1"}
	k2 := secretKey{Room: "r_room2", Msg: "msg2", ID: "sec2"}
	if err := ram.Hold(k1, "self", []string{"peerA"}, []byte("secret-one"), time.Minute, now); err != nil {
		t.Fatal(err)
	}
	if err := ram.Hold(k2, "self", []string{"peerA"}, []byte("secret-two"), time.Minute, now); err != nil {
		t.Fatal(err)
	}

	// Non-secret message replace/withdraw must NOT add a tombstone.
	ram.InvalidateIfHeld("r_room1", "ordinary-msg", now)
	if ram.Withdrawn("r_room1", "ordinary-msg", now) {
		t.Fatal("InvalidateIfHeld must not tombstone non-secret messages")
	}

	// Replacing/withdrawing a held secret wipes it and tombstones immediately.
	ram.InvalidateIfHeld("r_room1", "msg1", now)
	if !ram.Withdrawn("r_room1", "msg1", now) {
		t.Fatal("InvalidateIfHeld must tombstone held secret message")
	}
	if got, ok := ram.Take(k1, now); ok || len(got) != 0 {
		t.Fatalf("expected secret k1 dropped, got %q ok=%v", got, ok)
	}

	// DropRoom wipes and tombstones all held secrets in that room immediately.
	ram.DropRoom("r_room2", now)
	if !ram.Withdrawn("r_room2", "msg2", now) {
		t.Fatal("DropRoom must tombstone dropped secret carrier to block re-admission")
	}
	if err := ram.Admit(k2, "peerA", []byte("replayed"), time.Minute, now); err == nil {
		t.Fatal("Admit must refuse re-admission after DropRoom tombstone")
	}
	if got, ok := ram.Take(k2, now); ok || len(got) != 0 {
		t.Fatalf("expected secret k2 dropped on DropRoom, got %q ok=%v", got, ok)
	}
	if len(ram.List(now)) != 0 {
		t.Fatalf("expected zero remaining secrets, got %+v", ram.List(now))
	}
	// Verify underlying byte buffer was zeroed.
	k3 := secretKey{Room: "r_room3", Msg: "msg3", ID: "sec3"}
	if err := ram.Hold(k3, "self", []string{"peerA"}, []byte("secret-three"), time.Minute, now); err != nil {
		t.Fatal(err)
	}
	e := ram.entries[k3]
	raw := e.data
	ram.DropRoom("r_room3", now)
	if !bytes.Equal(raw, make([]byte, len(raw))) {
		t.Fatalf("DropRoom did not zero underlying secret bytes: %x", raw)
	}
}
