package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestARevokeAfterTheAuthorRestartedWithdrawsAndTheRecipientRefusesOnceItAppliesTheWithdrawal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns, _ := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	a.tick()
	sa, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	sb, err := OpenSurface(ctx, b.m, b.r, SurfaceOpts{Name: "b"})
	if err != nil {
		t.Fatal(err)
	}
	alice, bob := "alice@"+short(a.id), "bob@"+short(b.id)
	sent, err := sa.SendSecret(ctx, SecretSendInput{Agent: alice, Room: room, ToMachines: []string{b.id}, Data: []byte("hunter2")})
	if err != nil {
		t.Fatal(err)
	}
	b.pullAll(room, a.fnode)
	a.tickSecrets()
	if got, err := sb.TakeSecret(ctx, bob, room, sent.ID); err != nil || string(got) != "hunter2" {
		t.Fatalf("the recipient before the revoke: %q %v", got, err)
	}
	a.m.secrets = newSecretRAM()
	rv, err := sa.RevokeSecret(ctx, alice, "", sent.ID)
	if err != nil || !rv.Withdrawn || rv.AlreadyWithdrawn || rv.Dropped || rv.Msg != sent.ID {
		t.Fatalf("revoke after a restart: %+v %v", rv, err)
	}
	b.pullAll(room, a.fnode)
	b.tickSecrets()
	if _, err := sb.TakeSecret(ctx, bob, room, sent.ID); err == nil {
		t.Fatal("the recipient served a withdrawn secret")
	}
	if got, ok := b.m.TakeSecret(ctx, room, sent.ID, sent.Secret); ok {
		t.Fatalf("the machine served a withdrawn secret: %q", got)
	}
	again, err := sa.RevokeSecret(ctx, alice, "", sent.ID[:12])
	if err != nil || !again.Withdrawn || !again.AlreadyWithdrawn {
		t.Fatalf("a second revoke: %+v %v", again, err)
	}
	if _, err := sb.RevokeSecret(ctx, bob, "", sent.ID); err == nil {
		t.Fatal("a recipient withdrew the author's secret")
	}
}

func TestAWithdrawnPeerCarrierSharingTheSecretIdDoesNotBlockTheAuthorsRevoke(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns, _ := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	a.tick()
	sa, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	sb, err := OpenSurface(ctx, b.m, b.r, SurfaceOpts{Name: "b"})
	if err != nil {
		t.Fatal(err)
	}
	alice, bob := "alice@"+short(a.id), "bob@"+short(b.id)
	sent, err := sa.SendSecret(ctx, SecretSendInput{Agent: alice, Room: room, ToMachines: []string{b.id}, Data: []byte("hunter2")})
	if err != nil {
		t.Fatal(err)
	}
	b.pullAll(room, a.fnode)
	b.tick()
	reg, err := sb.Register(ctx, "test", "bob", "/w/bob")
	if err != nil {
		t.Fatal(err)
	}
	peer, err := b.m.Send(ctx, Draft{Room: room, Agent: reg.Label, Text: "a copy of the id", Secret: sent.Secret})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.m.Withdraw(ctx, room, reg.Label, peer.ID); err != nil {
		t.Fatal(err)
	}
	a.pullAll(room, b.fnode)
	rv, err := sa.RevokeSecret(ctx, alice, "", sent.Secret)
	if err != nil || !rv.Withdrawn || rv.Msg != sent.ID {
		t.Fatalf("revoke with a peer carrier of the same secret id: %+v %v", rv, err)
	}
	if _, err := sb.RevokeSecret(ctx, bob, "", sent.ID); err == nil {
		t.Fatal("a recipient withdrew the author's secret")
	}
}

func TestARevokeOfAnUnknownIdKeepsTheLocalCopy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns, _ := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	a.tick()
	sa, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	alice := "alice@" + short(a.id)
	sent, err := sa.SendSecret(ctx, SecretSendInput{Agent: alice, Room: room, ToMachines: []string{b.id}, Data: []byte("hunter2")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sa.RevokeSecret(ctx, alice, "", strings.Repeat("0", 12)); err == nil {
		t.Fatal("revoked an unknown id")
	}
	if !a.m.secrets.Holds(room, sent.ID) {
		t.Fatal("a refused revoke dropped the copy")
	}
}

func TestASecretSendRefusesATextHoldingTheSecretWithoutEchoingIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns, _ := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	a.tick()
	sa, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	alice := "alice@" + short(a.id)
	secret := []byte("p4ss/w0rd+x")
	for _, f := range SecretForms(secret) {
		text := "use this: " + string(f)
		_, err := sa.SendSecret(ctx, SecretSendInput{Agent: alice, Room: room, Text: text, ToMachines: []string{b.id}, Data: secret})
		if err == nil || strings.Contains(err.Error(), string(f)) {
			t.Fatalf("text with %q: %v", f, err)
		}
	}
	if got := a.m.secrets.List(a.m.now()); len(got) != 0 {
		t.Fatalf("%d secrets held after refused sends", len(got))
	}
	if _, err := sa.SendSecret(ctx, SecretSendInput{Agent: alice, Room: room, Text: "the deploy key", ToMachines: []string{b.id}, Data: secret}); err != nil {
		t.Fatalf("an ordinary text: %v", err)
	}
}

func TestTheFirstFailureAfterManyHealthyRepushesBacksOffFromTheMinimum(t *testing.T) {
	t.Parallel()
	ns, ms := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	sendCarrier(t, a, room, []*xnode{b}, "pw", 24*time.Hour)
	b.pullAll(room, a.fnode)
	a.tickSecrets()
	for range 8 {
		a.advance(secretRepushEvery + time.Second)
		a.tickSecrets()
	}
	healthy := ms.putsOf(a.id, b.id)
	if healthy != 9 {
		t.Fatalf("%d healthy pushes, want 9", healthy)
	}
	b.net.mu.Lock()
	b.net.down[b.id] = true
	b.net.mu.Unlock()
	a.advance(secretRepushEvery + time.Second)
	a.tickSecrets()
	if ms.putsOf(a.id, b.id) != healthy+1 {
		t.Fatalf("the failing push did not happen: %d", ms.putsOf(a.id, b.id))
	}
	a.advance(secretPutBackoffMin + time.Second)
	a.tickSecrets()
	if ms.putsOf(a.id, b.id) != healthy+2 {
		t.Fatalf("the retry after the first failure waited longer than the minimum backoff: %d", ms.putsOf(a.id, b.id))
	}
}

func TestARevokeWhoseWithdrawalCannotBeSentStillDropsTheSecretAndARetryFinishesIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns, _ := secretsNet(t, map[string]bool{"a": true, "b": true}, "a", "b")
	a, b := ns[0], ns[1]
	room := fileRoom(t, a.fnode, b.fnode)
	a.tick()
	sa, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	alice := "alice@" + short(a.id)
	sent, err := sa.SendSecret(ctx, SecretSendInput{Agent: alice, Room: room, ToMachines: []string{b.id}, Data: []byte("hunter2")})
	if err != nil {
		t.Fatal(err)
	}
	if !a.m.secrets.Holds(room, sent.ID) {
		t.Fatal("the author does not hold the secret")
	}
	a.m.setAside = func(string) error { return errors.New("disk full") }
	_, err = sa.RevokeSecret(ctx, alice, "", sent.ID)
	if err == nil || !strings.Contains(err.Error(), "dropped on this machine but the withdrawal was not sent") {
		t.Fatalf("revoke with a failing send: %v", err)
	}
	if a.m.secrets.Holds(room, sent.ID) {
		t.Fatal("the secret is still held after a failed revoke")
	}
	a.m.setAside = nil
	rv, err := sa.RevokeSecret(ctx, alice, "", sent.ID)
	if err != nil || !rv.Withdrawn || rv.AlreadyWithdrawn || rv.Dropped {
		t.Fatalf("the retry: %+v %v", rv, err)
	}
}
