package mcpshim

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// fakeDaemon serves h on a socket of its own and returns a client for it.
func fakeDaemon(t *testing.T, h http.Handler) *localapi.Client {
	t.Helper()
	dir, err := os.MkdirTemp(sockTemp(), "a2p2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return localapi.NewClient(sock)
}

// TestShimRefusesOlderDaemon: an MCP server of local API 2 in front of a
// daemon of API 1 (0.6.0, which has only /v1 and answers anything else
// with its mux's 404) or of a later API (which refuses /v2 with
// version_mismatch and gives its version at /version): every tool answers
// the same refusal, naming both versions and saying to run a2p2 stop
// (D91).
// Requirements: A1
func TestShimRefusesOlderDaemon(t *testing.T) {
	older := http.NewServeMux()
	older.HandleFunc("POST /v1/status", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"version":"0.6.0","features":["inbox_max_bytes"]}`))
	})
	newer := http.NewServeMux()
	newer.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"version":"0.9.0","api":3}`))
	})
	newer.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":"the a2p2 daemon is version 0.9.0 and this program is older or newer: run a2p2 stop","code":"version_mismatch","retryable":false}`))
	})
	for _, x := range []struct {
		name, version string
		h             http.Handler
	}{{"older", "0.6.0", older}, {"newer", "0.9.0", newer}} {
		t.Run(x.name, func(t *testing.T) {
			a := connect(t, fakeDaemon(t, x.h), "alice")
			want := localapi.VersionText(x.version, localapi.Program)
			for _, tool := range []struct {
				name string
				args map[string]any
			}{
				{"whoami", nil}, {"peers", nil}, {"inbox", nil}, {"inbox", map[string]any{"peek": true}},
				{"send", map[string]any{"text": "hi"}}, {"ask_human", map[string]any{"question": "ok?"}},
				{"reply", map[string]any{"id": "0123456789ab", "text": "re"}}, {"ack", map[string]any{"id": "0123456789ab"}},
			} {
				r := refusal(t, a, tool.name, tool.args)
				if r.Code != node.ErrorVersion || r.Retryable || r.Error != want {
					t.Fatalf("%s %v: %+v, want %q", tool.name, tool.args, r, want)
				}
			}
		})
	}
}
