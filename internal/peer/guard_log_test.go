package peer

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type recLog struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (c *recLog) Enabled(context.Context, slog.Level) bool { return true }
func (c *recLog) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	c.recs = append(c.recs, r)
	c.mu.Unlock()
	return nil
}
func (c *recLog) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *recLog) WithGroup(string) slog.Handler      { return c }

func TestASecretRouteLogsNoRoomOrMessageIdAndASuccessIsNotInfo(t *testing.T) {
	logs := &recLog{}
	prev := slog.Default()
	slog.SetDefault(slog.New(logs))
	t.Cleanup(func() { slog.SetDefault(prev) })
	h := guard(newLimiters(), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }), nil)
	lc := testConn(t, poolMember, func(string) bool { return true })
	room, msg, id := "r_"+strings.Repeat("a", 32), strings.Repeat("b", 64), strings.Repeat("c", 32)
	r := httptest.NewRequest(http.MethodPut, secretPathOf(room, msg, id), nil)
	r = r.WithContext(context.WithValue(r.Context(), connKey{}, lc))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d", w.Code)
	}
	seen := false
	for _, rec := range logs.recs {
		if rec.Message != "peer request" {
			continue
		}
		seen = true
		if rec.Level >= slog.LevelInfo {
			t.Errorf("a 204 secret transfer logged at %v", rec.Level)
		}
		rec.Attrs(func(a slog.Attr) bool {
			if v := a.Value.String(); strings.Contains(v, room[:10]) || strings.Contains(v, msg[:10]) || strings.Contains(v, id[:10]) {
				t.Errorf("the log holds an id: %s=%s", a.Key, v)
			}
			return true
		})
	}
	if !seen {
		t.Fatal("no peer request line")
	}
}
