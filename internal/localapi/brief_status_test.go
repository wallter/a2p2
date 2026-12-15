package localapi

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// Requirements: A1
func TestBriefStatusMatchesFullWithoutReadingStore(t *testing.T) {
	a, _ := newPair(t)
	ctx := t.Context()
	var full Status
	raw, err := a.c.CallRaw(ctx, "status", StatusReq{}, &full)
	if err != nil || len(full.Rooms) == 0 {
		t.Fatalf("full status: %+v, %v", full, err)
	}
	// Older API 2 daemons ignore the new request field.
	var legacy BriefStatus
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	if err := a.st.Close(); err != nil {
		t.Fatal(err)
	}
	brief, err := a.c.BriefStatus(ctx)
	if err != nil || brief.Node != a.id || brief.Local != a.s.LocalRoom() || !reflect.DeepEqual(brief, legacy) {
		t.Fatalf("brief %+v, legacy %+v: %v", brief, legacy, err)
	}
	var fields map[string]json.RawMessage
	reply, err := a.c.CallRaw(ctx, "status", StatusReq{Brief: true}, &fields)
	if err != nil || len(fields) != 3 || fields["node"] == nil || fields["local"] == nil || fields["features"] == nil {
		t.Fatalf("brief status fields %v: %v", fields, err)
	}
	t.Logf("full %d bytes, brief %d bytes", len(raw), len(reply))
}

// Measure the daemon connection check over its socket, including the
// response body read. The client does not decode either reply.
func BenchmarkStatusProbe(b *testing.B) {
	a, _ := newPair(b)
	ctx := b.Context()
	for i := range 32 {
		if err := a.c.Call(ctx, "register", RegisterReq{Harness: "test", Label: fmt.Sprintf("reader%d", i)}, nil); err != nil {
			b.Fatal(err)
		}
	}
	for _, brief := range []bool{false, true} {
		b.Run(fmt.Sprintf("brief=%t", brief), func(b *testing.B) {
			req := StatusReq{Brief: brief}
			var size int
			for b.Loop() {
				raw, err := a.c.CallRaw(ctx, "status", req, nil)
				if err != nil {
					b.Fatal(err)
				}
				size = len(raw)
			}
			b.ReportMetric(float64(size), "reply-B/op")
		})
	}
}

// Requirements: A1
func TestPeerStatusMatchesRecentAgents(t *testing.T) {
	a, _ := newPair(t)
	ctx := t.Context()
	active := time.Now().Add(time.Hour)
	for i := node.MaxPeerAgents + 8; i > 0; i-- {
		agent, err := a.s.Register(ctx, "test", fmt.Sprintf("reader%02d", i), "/private")
		if err != nil {
			t.Fatal(err)
		}
		if i > node.MaxPeerAgents {
			if err := a.st.MarkActive(ctx, agent.ID, active, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
	full := call[Status](t, a.c, "status", StatusReq{})
	want, n := node.RecentAgents(full.Agents, time.Now(), node.MaxPeerAgents)
	for i := range want {
		want[i].Cwd = ""
	}
	got := call[Status](t, a.c, "status", StatusReq{PeersOnly: true})
	if got.Node != full.Node || got.Local != full.Local || got.Network.State != full.Network.State || len(got.Rooms) != len(full.Rooms) || got.AgentsOmitted != n || n < 8 || !reflect.DeepEqual(got.Agents, want) {
		t.Fatalf("got %v omitted %d, want %v omitted %d", got.Agents, got.AgentsOmitted, want, n)
	}
	userError(t, a.c, "status", StatusReq{PeersOnly: true, Brief: true})
	userError(t, a.c, "status", StatusReq{PeersOnly: true, LocalAgent: "reader01"})
}

func BenchmarkPeerStatus(b *testing.B) {
	a, _ := newPair(b)
	ctx := b.Context()
	for i := range 256 {
		if _, err := a.s.Register(ctx, "test", fmt.Sprintf("reader%d", i), "/tmp/test"); err != nil {
			b.Fatal(err)
		}
	}
	for _, only := range []bool{false, true} {
		b.Run(fmt.Sprintf("peers_only=%t", only), func(b *testing.B) {
			req := StatusReq{PeersOnly: only}
			var size int
			for b.Loop() {
				raw, err := a.c.CallRaw(ctx, "status", req, &Status{})
				if err != nil {
					b.Fatal(err)
				}
				size = len(raw)
			}
			b.ReportMetric(float64(size), "reply-B/op")
		})
	}
}

// Requirements: A1
func TestRegistrationFeaturesAreOptInAndMatchStatus(t *testing.T) {
	a, _ := newPair(t)
	ctx := t.Context()
	req := RegisterReq{Harness: "cli", Label: "reader"}
	var plain RegisterResp
	raw, err := a.c.CallRaw(ctx, "register", req, &plain)
	var fields map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &fields) != nil || fields["features"] != nil || plain.ID == "" {
		t.Fatalf("ordinary registration %s, %v", raw, err)
	}
	req.WithFeatures = true
	full := call[RegisterResp](t, a.c, "register", req)
	brief, err := a.c.BriefStatus(ctx)
	if err != nil || full.ID != plain.ID || len(full.Features) == 0 || !reflect.DeepEqual(full.Features, brief.Features) {
		t.Fatalf("registration %+v, status %+v, err %v", full, brief, err)
	}
}

// Requirements: I1
func TestStatusSamplesOpenFilesOnlyOnRequest(t *testing.T) {
	a, _ := newPair(t)
	plain := call[map[string]json.RawMessage](t, a.c, "status", StatusReq{})
	if _, exists := plain["open_files"]; exists {
		t.Fatal("ordinary status included doctor fields")
	}
	for _, q := range []StatusReq{{Brief: true}, {PeersOnly: true}, {LocalAgent: "a"}} {
		q.OpenFiles = true
		userError(t, a.c, "status", q)
	}
	sample := openFiles()
	got := call[Status](t, a.c, "status", StatusReq{OpenFiles: true})
	if sample == nil {
		if got.OpenFiles != nil {
			t.Fatalf("unexpected count: %+v", got.OpenFiles)
		}
		return
	}
	if got.OpenFiles == nil || got.OpenFiles.Limit != sample.Limit || (got.OpenFiles.Exhausted == "" && got.OpenFiles.Used == 0) {
		t.Fatalf("daemon sample %+v, expected limit %d", got.OpenFiles, sample.Limit)
	}
}
