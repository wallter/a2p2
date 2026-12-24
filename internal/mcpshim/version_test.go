package mcpshim

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func fakeDaemon(t *testing.T, h http.Handler) *localapi.Client {
	t.Helper()
	dir, err := os.MkdirTemp(surfacetest.SockTemp(), "a2p2")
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

func TestShimRefusesOlderDaemon(t *testing.T) {
	t.Parallel()
	older := http.NewServeMux()
	newer := http.NewServeMux()
	newer.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"version":"0.9.0"}`))
	})
	newer.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":"the a2p2 daemon is version 0.9.0 and this program is older or newer: run a2p2 stop","code":"version_mismatch","retryable":false}`))
	})
	for _, x := range []struct {
		name, version string
		h             http.Handler
	}{{"older", "of another version", older}, {"newer", "0.9.0", newer}} {
		t.Run(x.name, func(t *testing.T) {
			a := connect(t, fakeDaemon(t, x.h), "alice")
			want := localapi.VersionText(localapi.VersionResp{Version: x.version}, localapi.Program)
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
