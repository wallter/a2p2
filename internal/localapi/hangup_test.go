package localapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAnInboxWaitWhoseClientHangsUpIsNotLoggedAsAnInternalError(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	calls := CallTable{}
	handle(calls, "inbox", func(ctx context.Context, _ Empty) (Empty, error) {
		return Empty{}, errors.New("sql: Rows are closed")
	})
	h := serve("inbox", calls["inbox"], func(string) {})
	hung, hangUp := context.WithCancel(t.Context())
	hangUp()
	req := httptest.NewRequest(http.MethodPost, Prefix+"inbox", strings.NewReader("{}")).WithContext(hung)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if strings.Contains(logs.String(), "level=ERROR") || rec.Code == http.StatusInternalServerError || strings.Contains(rec.Body.String(), "internal error") {
		t.Fatalf("a hung-up client was answered as an internal error: %d %q\nlog: %s", rec.Code, rec.Body.String(), logs.String())
	}
	if !strings.Contains(logs.String(), "level=DEBUG") || strings.Contains(logs.String(), "err=") || strings.Contains(logs.String(), "Rows are closed") {
		t.Fatalf("want one debug line without the error body: %s", logs.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, Prefix+"inbox", strings.NewReader("{}")))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("a real internal error with a live client must still be logged and answered: %d %s", rec.Code, logs.String())
	}
}
