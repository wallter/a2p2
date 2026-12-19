package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/store"
)

func TestNewNonHumanLabelsDefaultToAddressedWhileHumanAndExistingStayAll(t *testing.T) {
	d := newDaemonForCLI(t)

	if _, err := d.s.Register(t.Context(), "test", "legacy", "/w/legacy"); err != nil {
		t.Fatal(err)
	}
	if err := d.st.SetLevels(t.Context(), "legacy", nil, true, store.LevelAll, nil); err != nil {
		t.Fatal(err)
	}

	if _, err := d.s.Register(t.Context(), "test", "fresh", "/w/fresh"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "plain room note"); err != nil {
		t.Fatal(err)
	}

	out, _, err := d.run(t, false, "", "inbox", "--as", "fresh")
	if err != nil || !strings.Contains(out, "no unread messages") {
		t.Fatalf("fresh agent at default addressed saw room-wide post: %q %v", out, err)
	}

	out, _, err = d.run(t, false, "", "inbox", "--as", "legacy")
	if err != nil || !strings.Contains(out, "plain room note") {
		t.Fatalf("grandfathered agent missed room-wide post: %q %v", out, err)
	}

	out, _, err = d.run(t, true, "", "inbox", "--person")
	if err != nil || !strings.Contains(out, "plain room note") {
		t.Fatalf("human missed room-wide post: %q %v", out, err)
	}

	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "@everyone notice"); err != nil {
		t.Fatal(err)
	}
	out, _, err = d.run(t, false, "", "inbox", "--as", "fresh")
	if err != nil || !strings.Contains(out, "@everyone notice") {
		t.Fatalf("fresh agent at default addressed missed @everyone post: %q %v", out, err)
	}
}

func TestLevelCommandReadsAndSetsWithoutMarkingMailSeenAndCoversFutureRooms(t *testing.T) {
	d := newDaemonForCLI(t)
	if _, err := d.s.Register(t.Context(), "test", "worker", "/w/worker"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.run(t, false, "", "send", "--as", "alice", "--to", "worker", "keep unread"); err != nil {
		t.Fatal(err)
	}

	out, _, err := d.run(t, false, "", "level", "--as", "worker")
	if err != nil || !strings.Contains(out, "local\taddressed") {
		t.Fatalf("level list: %q %v", out, err)
	}

	out, _, err = d.run(t, false, "", "level", "--as", "worker", "all")
	if err != nil || !strings.Contains(out, "local\tall") {
		t.Fatalf("level set all: %q %v", out, err)
	}

	inOut, _, err := d.run(t, false, "", "inbox", "--as", "worker")
	if err != nil || !strings.Contains(inOut, "keep unread") {
		t.Fatalf("level command marked existing unread mail seen: %q %v", inOut, err)
	}

	jout, _, err := d.run(t, false, "", "level", "--as", "worker", "--room", "local", "--json", "none")
	if err != nil {
		t.Fatalf("level set room json: %v", err)
	}
	var lr localapi.LevelResp
	if err := json.Unmarshal([]byte(jout), &lr); err != nil || len(lr.Levels) != 1 || lr.Levels[0].Level != store.LevelNone {
		t.Fatalf("level json: %q %v", jout, err)
	}

	if _, _, err := d.run(t, false, "", "level", "--as", "worker", "all"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := d.run(t, true, "", "room", "create", "later"); err != nil {
		t.Fatal(err)
	}
	out, _, err = d.run(t, false, "", "level", "--as", "worker", "--room", "later")
	if err != nil || !strings.Contains(out, "later\tall") {
		t.Fatalf("future room did not inherit updated default level: %q %v", out, err)
	}

	if _, _, err := d.run(t, false, "", "level", "--as", "worker", "bogus"); err == nil {
		t.Fatal("expected invalid level refusal")
	}
	if _, _, err := d.run(t, true, "", "level", "--person", "addressed"); err == nil {
		t.Fatal("expected human level refusal")
	}
}
