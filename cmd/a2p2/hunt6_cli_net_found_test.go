package main

// A hunt test for status: a machine whose short id another known machine
// shares is written in full and marked, on this machine's own line and on
// every peer line, as print.go promises ("short unless another machine
// shares the id"; machineShown) and the daemon's id_shared marks say
// (D65).

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
)

// huntStatus runs a2p2 status against a daemon whose answer lists the
// given peers and says this machine's own short id is shared, as the
// daemon does when another known machine has it too; it returns what
// status wrote and the daemon's own full key.
func huntStatus(t *testing.T, peers []localapi.Peer) (string, string) {
	t.Helper()
	cliHome(t)
	own := ""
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
			own = st.Node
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
	out, _, err := d.run(t, false, "", "status")
	if err != nil {
		t.Fatal(err)
	}
	return out, own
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
	out, own := huntStatus(t, peers)
	if len(own) != 64 {
		t.Fatalf("the daemon's own key %q is not a full node id", own)
	}
	for _, want := range []string{own, one, two, "[" + idSharedWords + "]"} {
		if !strings.Contains(out, want) {
			t.Errorf("status does not write %q in full and marked:\n%s", want, out)
		}
	}
}
