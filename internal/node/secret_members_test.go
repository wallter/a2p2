package node

import (
	"context"
	"slices"
	"testing"
)

func TestASecretToTheRoomsMembersReachesEveryOtherMemberAndNotTheSender(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ns, _ := secretsNet(t, map[string]bool{"a": true, "b": true, "c": true}, "a", "b", "c")
	a, b, c := ns[0], ns[1], ns[2]
	room := fileRoom(t, a.fnode, b.fnode, c.fnode)
	a.tick()
	sa, err := OpenSurface(ctx, a.m, a.r, SurfaceOpts{Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := sa.SendSecret(ctx, SecretSendInput{Agent: "alice@" + short(a.id), Room: room, RoomMembers: true, Data: []byte("hunter2")})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{b.id, c.id}
	slices.Sort(want)
	if !slices.Equal(sent.Machines, want) || slices.Contains(sent.Machines, a.id) {
		t.Fatalf("recipients %v, want %v", sent.Machines, want)
	}
	b.pullAll(room, a.fnode)
	c.pullAll(room, a.fnode)
	a.tickSecrets()
	for _, n := range []*xnode{b, c} {
		got, ok := n.m.TakeSecret(ctx, room, sent.ID, sent.Secret)
		if !ok || string(got) != "hunter2" {
			t.Fatalf("%s did not receive the bytes: %q %v", n.name, got, ok)
		}
	}
}
