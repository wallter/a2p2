package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/store"
)

func TestNewNonHumanLabelsDefaultToAddressedWhileHumanAndExistingStayAll(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)

	if _, err := d.s.Register(t.Context(), "test", "legacy", "/w/legacy"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.st.SetLevels(t.Context(), "legacy", nil, true, store.LevelAll, nil); err != nil {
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
	t.Parallel()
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

	if _, _, err := d.run(t, false, "", "level", "--as", "worker", "all"); err == nil || !strings.Contains(err.Error(), "setting level requires --room ROOM") {
		t.Fatalf("expected missing --room/--all-rooms guard, got %v", err)
	}
	if _, _, err := d.run(t, false, "", "level", "--as", "worker", "--room", "local", "--all-rooms", "all"); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("expected --room + --all-rooms refusal, got %v", err)
	}
	if _, _, err := d.run(t, false, "", "level", "--as", "worker", "--all-rooms"); err == nil || !strings.Contains(err.Error(), "--all-rooms requires a level") {
		t.Fatalf("expected --all-rooms without level refusal, got %v", err)
	}

	out, _, err = d.run(t, false, "", "level", "--as", "worker", "--all-rooms", "all")
	if err != nil || !strings.Contains(out, "level all in local") || !strings.Contains(out, "default level for new rooms: all") {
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

	if _, _, err := d.run(t, false, "", "level", "--as", "worker", "--all-rooms", "all"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := d.run(t, true, "", "room", "create", "later"); err != nil {
		t.Fatal(err)
	}
	out, _, err = d.run(t, false, "", "level", "--as", "worker", "--room", "later")
	if err != nil || !strings.Contains(out, "later\tall") {
		t.Fatalf("future room did not inherit updated default level: %q %v", out, err)
	}

	if _, _, err := d.run(t, false, "", "level", "--as", "worker", "--room", "local", "bogus"); err == nil {
		t.Fatal("expected invalid level refusal")
	}
	if _, _, err := d.run(t, true, "", "level", "--person", "--room", "local", "addressed"); err == nil {
		t.Fatal("expected human level refusal")
	}
}

func TestLevelCommandRefusesOlderDaemonWithoutDefaultLevelFeature(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != localapi.Prefix+"register" {
				h.ServeHTTP(w, r)
				return
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			var resp localapi.RegisterResp
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err == nil {
				resp.Features = slices.DeleteFunc(resp.Features, func(f string) bool {
					return f == localapi.FeatureDefaultLevel
				})
				body, _ := json.Marshal(resp)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(rec.Code)
				_, _ = w.Write(body)
				return
			}
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
		})
	})

	if _, _, err := d.run(t, false, "", "level", "--as", "worker", "--all-rooms", "none"); err == nil || !localapi.IsVersion(err) || !strings.Contains(err.Error(), localapi.FeatureDefaultLevel) {
		t.Fatalf("expected version_mismatch naming %s, got %v", localapi.FeatureDefaultLevel, err)
	}
	out, _, err := d.run(t, false, "", "level", "--as", "worker", "--room", "local", "none")
	if err != nil || !strings.Contains(out, "level none in local") {
		t.Fatalf("scoped level on older daemon should still work: %q %v", out, err)
	}
}

func TestLevelSaysWhereANewRoomAndANewLabelStart(t *testing.T) {
	t.Parallel()
	d := newDaemonForCLI(t)
	show := func() string {
		out, _, err := d.run(t, false, "", "level", "--as", "worker")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := show(); !strings.Contains(out, "no agent here is called worker yet; a new one reads each room at level addressed") {
		t.Fatalf("the default: %q", out)
	}
	if _, _, err := d.run(t, false, "", "level", "--as", "worker", "--all-rooms", "all"); err != nil {
		t.Fatal(err)
	}
	if out := show(); !strings.Contains(out, "a new room starts at all; a new label starts at addressed") {
		t.Fatalf("after --all-rooms: %q", out)
	}
}
