package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
)

// statusWith answers status with the networking state n; every other
// call goes to the daemon.
func statusWith(n localapi.Network) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v2/status" {
				_ = json.NewEncoder(w).Encode(localapi.Status{Network: n})
				return
			}
			h.ServeHTTP(w, r)
		})
	}
}

func cliHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("A2P2_HOME", home)
}

// D92: a "listen" key left in config.json is not net on's default any
// more: net on without an address asks for 0.0.0.0:7423.
func TestNetOnWithoutAnAddressIgnoresAConfigListen(t *testing.T) {
	cliHome(t)
	home := os.Getenv("A2P2_HOME")
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"listen":"127.0.0.1:9"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var got localapi.NetReq
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v2/net" {
				_ = json.NewDecoder(r.Body).Decode(&got)
				http.Error(w, `{"error":"stop here"}`, http.StatusBadRequest)
				return
			}
			h.ServeHTTP(w, r)
		})
	})
	_, serr, _ := d.run(t, true, "yes\n", "net", "on")
	if got.State != "on" || got.Listen != "0.0.0.0:7423" || strings.Contains(serr, "127.0.0.1:9") {
		t.Fatalf("net on asked %+v: %q", got, serr)
	}
}
