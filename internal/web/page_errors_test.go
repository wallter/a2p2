package web

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// logged runs f and returns what it logged. The log is the process's, so the
// tests that use it do not run in parallel.
func logged(t *testing.T, f func()) string {
	t.Helper()
	var b bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&b, nil)))
	defer slog.SetDefault(old)
	f()
	return b.String()
}

func TestAPageErrorIsLoggedWithoutContentAndSaysWhatToDo(t *testing.T) {
	e := setup(t)
	if err := e.st.Close(); err != nil {
		t.Fatal(err)
	}
	var code int
	var body []byte
	log := logged(t, func() { code, body = e.do(t, "GET", "/api/state?room=SECRET-QUERY", nil, nil) })
	if code != http.StatusInternalServerError || !strings.Contains(string(body), "a2p2 doctor") || !strings.Contains(string(body), "daemon.log") {
		t.Errorf("answer %d %s", code, body)
	}
	if strings.Count(log, "level=ERROR") != 1 || !strings.Contains(log, "path=/api/state") || !strings.Contains(log, "database is closed") {
		t.Errorf("log: %q", log)
	}
	if strings.Contains(log, "SECRET") || strings.Contains(log, tok) {
		t.Errorf("the log holds the query or the token: %q", log)
	}
	if strings.Contains(string(body), "database") {
		t.Errorf("the page is given the internal error: %s", body)
	}
}

func TestAPageRequestThatRanOutOfTimeOrWasGivenUp(t *testing.T) {
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		err    error
		code   int
		logged bool
	}{
		{"it took too long", context.Background(), context.DeadlineExceeded, http.StatusServiceUnavailable, true},
		{"the browser gave up", gone, context.Canceled, http.StatusServiceUnavailable, false},
		{"the browser gave up during a query", gone, http.ErrHandlerTimeout, http.StatusServiceUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/api/state", nil).WithContext(tc.ctx)
			log := logged(t, func() { WriteErr(w, r, tc.err) })
			if w.Code != tc.code || (log != "") != tc.logged {
				t.Fatalf("answer %d %s, log %q", w.Code, w.Body, log)
			}
			if tc.logged && !strings.Contains(w.Body.String(), "too long") {
				t.Errorf("answer %s", w.Body)
			}
		})
	}
}
