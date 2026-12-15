package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// Let the pull handler set its normal waiting deadline in memory.
type pullRecorder struct{ *httptest.ResponseRecorder }

func (pullRecorder) SetWriteDeadline(time.Time) error { return nil }

type interruptedBody struct{ context.CancelFunc }

func (b interruptedBody) Read([]byte) (int, error) {
	b.CancelFunc()
	return 0, io.ErrUnexpectedEOF
}

type pullAnswer func(context.Context) (*node.PullResponse, error)

func (answer pullAnswer) Serve(ctx context.Context, _ string, _ *node.PullRequest) (*node.PullResponse, error) {
	return answer(ctx)
}

// A requester may abandon a wait while a pull is held, being rebuilt
// or ready to write. Only an active requester can receive a refusal.
func TestAbandonedPullIsLoggedSeparatelyFromAnUnavailableServer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel bool
		err    error
		status int
	}{
		{"reading", true, nil, 0},
		{"held", true, context.Canceled, 0},
		{"rebuilding", true, &node.PullError{Status: 503, Code: node.CodeUnavailable}, 0},
		{"ready", true, nil, 0},
		{"unavailable", false, &node.PullError{Status: 503, Code: node.CodeUnavailable}, 503},
		{"closing", false, context.Canceled, 503},
		{"answered", false, nil, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
			defer slog.SetDefault(old)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			lc := testConn(t, poolMember, func(string) bool { return true })
			req := httptest.NewRequestWithContext(context.WithValue(ctx, connKey{}, lc), http.MethodPost, pathPullV3, bytes.NewReader(openingJSON(60000)))
			if tc.name == "reading" {
				req.Body = io.NopCloser(interruptedBody{cancel})
			}
			listener, closeListener := context.WithCancel(t.Context())
			defer closeListener()
			h := newPullServer(listener, pullAnswer(func(serveCtx context.Context) (*node.PullResponse, error) {
				if tc.name == "reading" {
					t.Fatal("interrupted body reached the node")
				}
				if tc.name == "closing" {
					closeListener()
					<-serveCtx.Done()
				}
				if tc.cancel {
					cancel()
				}
				return &node.PullResponse{V: node.PullVersion, Same: true, Log: node.PullLog{Heads: []string{tHead}}}, tc.err
			}))
			w := pullRecorder{httptest.NewRecorder()}
			guard(newLimiters(), h, nil).ServeHTTP(w, req)
			var entry struct {
				Status         *int
				Outcome, Level string
			}
			if err := json.Unmarshal(buf.Bytes(), &entry); err != nil || entry.Status == nil || *entry.Status != tc.status {
				t.Fatalf("want status %d in log, got %s", tc.status, buf.String())
			}
			if tc.cancel {
				if entry.Outcome != "canceled" || entry.Level != "DEBUG" || w.Body.Len() != 0 || w.Header().Get("Retry-After") != "" {
					t.Fatalf("abandoned request: log %s, response %q", buf.String(), w.Body.String())
				}
			} else if w.Code != tc.status || entry.Outcome != "" || (tc.status == 503 && w.Header().Get("Retry-After") == "") {
				t.Fatalf("live request: log %s, response %d %v", buf.String(), w.Code, w.Header())
			}
		})
	}
}

func TestStatusWriterKeepsImplicitOK(t *testing.T) {
	sw := &statusWriter{ResponseWriter: httptest.NewRecorder()}
	if _, err := sw.Write([]byte("answer")); err != nil {
		t.Fatal(err)
	}
	sw.WriteHeader(http.StatusServiceUnavailable)
	if sw.code != http.StatusOK {
		t.Fatalf("logged status %d after body started", sw.code)
	}
}
