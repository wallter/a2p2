package localapi

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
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
