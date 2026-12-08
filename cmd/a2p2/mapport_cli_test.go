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
			if r.URL.Path == "/v1/status" {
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

// D88: --map-port is refused before anything is asked or recorded, with
// what to do instead: a hub, a port forwarded by hand, an overlay network.
func TestNetOnRefusesMapPortWithAPointerToTheHub(t *testing.T) {
	cliHome(t)
	d := newDaemonForCLIWith(t, statusWith(localapi.Network{State: "off"}))
	_, serr, err := d.run(t, true, "yes\n", "net", "on", "127.0.0.1:0", "--map-port")
	if err == nil || strings.Contains(serr, "Apply this?") || !strings.Contains(err.Error()+serr, "--map-port was removed") ||
		!strings.Contains(err.Error()+serr, "Hub deployment") || !strings.Contains(err.Error()+serr, "recipes/overlay-network.md") {
		t.Fatalf("net on --map-port: %q %v", serr, err)
	}
}

// D88: a stored decision that asked for port mapping is listed in status
// as listening without it, with what to do instead.
func TestStatusSaysAStoredMapPortDecisionMapsNothing(t *testing.T) {
	var out strings.Builder
	printNetwork(&out, localapi.Status{Network: localapi.Network{State: "on", Listen: "0.0.0.0:7423", MapPortRemoved: true}})
	if got := out.String(); !strings.Contains(got, "not mapped: this decision also asked the router") ||
		!strings.Contains(got, "recipes/overlay-network.md") {
		t.Fatalf("status:\n%s", got)
	}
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
			if r.URL.Path == "/v1/net" {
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
