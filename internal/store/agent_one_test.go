package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestAgentByIDIsOneAgentOrNone(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "a2p2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if _, err := st.TouchAgent(ctx, Agent{ID: "a@n", Label: "a", Harness: "h", Cwd: "/w"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if a, ok, err := st.AgentByID(ctx, "a@n"); err != nil || !ok || a.Label != "a" || a.Harness != "h" || a.Cwd != "/w" {
		t.Fatalf("%+v %v %v", a, ok, err)
	}
	if _, ok, err := st.AgentByID(ctx, "b@n"); err != nil || ok {
		t.Fatalf("%v %v", ok, err)
	}
}
