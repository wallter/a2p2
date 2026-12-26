package daemon

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/surfacetest"
)

func TestAPhoneStaysSignedInOverARestartUntilItIsStopped(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("starts daemons")
	}
	m := newMachineWith(t, "box", nil)
	const origin, login = "https://box.example.ts.net", "me@example.com"
	st := call[localapi.DoorResp](m, "remote/door", localapi.DoorReq{Set: "on", Origin: origin, Owner: login})
	if !st.On || st.Fault != "" {
		t.Fatalf("%+v", st)
	}
	var cookie *http.Cookie
	// What Tailscale Serve sends on.
	ask := func(method, path, token string, in any) (int, map[string]any) {
		b, _ := json.Marshal(in)
		r, err := http.NewRequest(method, "http://"+st.Listen+path, bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		r.Host = strings.TrimPrefix(origin, "https://")
		for k, v := range map[string]string{"Origin": origin, "Content-Type": "application/json", "Tailscale-User-Login": login, "Authorization": "Bearer " + token} {
			r.Header.Set(k, v)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		res, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		for _, c := range res.Cookies() {
			cookie = c
		}
		out := map[string]any{}
		body, _ := io.ReadAll(res.Body)
		_ = json.Unmarshal(body, &out)
		return res.StatusCode, out
	}
	_, got := ask("POST", "/api/door", "", map[string]bool{"new": true})
	code, _ := got["code"].(string)
	req := localapi.AllowRemoteReq{Code: code, May: []string{"see", "write"}}
	offer := call[localapi.AllowOfferResp](m, "allow/remote/offer", req)
	req.Expires, req.Text = offer.Expires, offer.Text
	given := call[localapi.Permission](m, "allow/remote", req)
	tab := func() string {
		c, got := ask("POST", "/api/session", "", map[string]string{})
		if c != 200 {
			t.Fatalf("session: %d %v", c, got)
		}
		return got["session"].(string)
	}
	status := "/api/remote/" + m.node + "/status"
	before := tab()
	if c, got := ask("GET", status, before, nil); c != 200 || got["name"] != "box" {
		t.Fatalf("%d %v", c, got)
	}
	m.stop()
	m.start()
	if again := call[localapi.DoorResp](m, "remote/door", localapi.DoorReq{}); again.Listen != st.Listen || again.Devices != 1 {
		t.Fatalf("after the restart %+v, before %+v", again, st)
	}
	surfacetest.Eventually(t, 10*time.Second, "the door after the restart", func() bool {
		r, err := http.Get("http://" + st.Listen + "/")
		if err == nil {
			r.Body.Close()
		}
		return err == nil
	})
	if c, _ := ask("GET", status, before, nil); c != 401 {
		t.Errorf("a token outlived the daemon: %d", c)
	}
	after := tab()
	if c, _ := ask("GET", status, after, nil); c != 200 {
		t.Errorf("after the restart: %d", c)
	}
	if off := m.setNet(node.NetworkOff); off.Door == nil || off.Door.Fault != "" || off.Door.Devices != 1 {
		t.Errorf("status with networking off: door %+v", off.Door)
	}
	after = tab()
	if c, _ := ask("GET", status, after, nil); c != 200 {
		t.Errorf("with networking off: %d", c)
	}
	call[localapi.PermissionsResp](m, "allow/stop", localapi.AllowStopReq{ID: given.ID})
	if c, _ := ask("GET", status, after, nil); c != 401 {
		t.Errorf("after the stop: %d", c)
	}
	if off := call[localapi.DoorResp](m, "remote/door", localapi.DoorReq{Set: "off"}); off.On || off.Devices != 0 {
		t.Errorf("%+v", off)
	}
	if _, err := http.Get("http://" + st.Listen + "/"); err == nil {
		t.Error("the door answers although it is off")
	}
}
