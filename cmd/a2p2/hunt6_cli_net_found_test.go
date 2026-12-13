package main

// A hunt test for status: a machine whose short id another known machine
// shares is written in full and marked, on this machine's own line and on
// every peer line, as print.go promises ("short unless another machine
// shares the id"; machineShown) and the daemon's id_shared marks say
// (D65).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/daemon"
	"github.com/wallter/a2p2/internal/harness"
	"github.com/wallter/a2p2/internal/localapi"
)

// huntStatus runs a2p2 status against a daemon whose answer lists the
// given peers and says this machine's own short id is shared, as the
// daemon does when another known machine has it too; it returns what
// status wrote and the daemon's own full key.
func huntStatus(t *testing.T, peers []localapi.Peer, command string) (string, string) {
	t.Helper()
	cliHome(t)
	d := newDaemonForCLIWith(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/status") {
				h.ServeHTTP(w, r)
				return
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			var st localapi.Status
			if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
				t.Error(err)
			}
			st.Peers = peers
			st.IDShared = true
			b, _ := json.Marshal(st)
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.Header().Del("Content-Length")
			w.Write(b)
		})
	})
	var out string
	if command == "doctor" {
		connectDaemon = func(context.Context, string) (*localapi.Client, error) {
			return nil, errors.New("the test's client is set")
		}
		t.Cleanup(func() { connectDaemon = daemon.Connect })
		c := newCmd(context.Background(), "doctor")
		c.home = t.TempDir()
		if err := os.Chmod(c.home, 0o700); err != nil {
			t.Fatal(err)
		}
		c.cl = d.cl
		var buf bytes.Buffer
		_ = runDoctor(c, &buf, harness.Options{HomeDir: t.TempDir(), StateDir: t.TempDir(), Binary: "/opt/a2p2",
			LookPath: func(string) (string, error) { return "", errors.New("not on PATH") }})
		out = buf.String()
	} else {
		var err error
		if out, _, err = d.run(t, false, "", command); err != nil {
			t.Fatal(err)
		}
	}
	st, err := d.s.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return out, st.Node
}

// Two machines in a room whose keys share the first 8 hex, and this
// machine's own short id shared too: status cannot tell the two apart by
// their short ids, so it writes all three keys in full and marks them
// (D65: "A key whose short id another has is written in full ... and
// marked id_shared"; print.go: ids are shown "short unless another
// machine shares the id").
func TestStatusWritesMachineKeysInFullWhenTheirShortIDIsShared(t *testing.T) {
	one := "1a2b3c4d" + strings.Repeat("1", 56)
	two := "1a2b3c4d" + strings.Repeat("2", 56)
	heard := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	peers := []localapi.Peer{
		{Node: one, Name: "one", IDShared: true, Addrs: []string{"10.0.0.1:7443"}, LastHeard: heard},
		{Node: two, Name: "two", IDShared: true, Addrs: []string{"10.0.0.2:7443"}, LastHeard: heard},
	}
	for _, command := range []string{"status", "doctor"} {
		out, own := huntStatus(t, peers, command)
		if len(own) != 64 {
			t.Fatalf("the daemon's own key %q is not a full node id", own)
		}
		// each key in full, and its mark on the same line
		for _, key := range []string{own, one, two} {
			line := ""
			for _, l := range strings.Split(out, "\n") {
				if strings.Contains(l, key) {
					line = l
				}
			}
			if !strings.Contains(line, key+" ["+idSharedWords+"]") {
				t.Errorf("%s does not write %s in full and marked on its line:\n%s", command, key, out)
			}
		}
	}
}
