package a2p2

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// recorder is a socket that records every route called on it.
type recorder struct {
	mu    sync.Mutex
	calls []string
}

func listen(t *testing.T) (string, *recorder) {
	t.Helper()
	home, err := os.MkdirTemp("/tmp", "a2p2") // macOS limits socket paths
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	ln, err := net.Listen("unix", filepath.Join(home, "sock"))
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		rec.calls = append(rec.calls, strings.TrimPrefix(r.URL.Path, "/v1/"))
		rec.mu.Unlock()
		w.Write([]byte("{}"))
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return home, rec
}

// B3: the client calls the routes on its list, refuses every other route
// of the daemon before dialing, and the socket saw only listed routes.
func TestBridgeClientRefusesRoutesOutsideItsList(t *testing.T) {
	home, rec := listen(t)
	c := New(home)
	ctx := context.Background()
	for _, r := range DaemonRoutes {
		err := c.Call(ctx, r, struct{}{}, nil)
		if allowed(r) {
			if err != nil {
				t.Errorf("listed route %s: %v", r, err)
			}
			continue
		}
		if !errors.Is(err, ErrRouteRefused) {
			t.Errorf("route %s: got %v, want a refusal", r, err)
		}
	}
	for _, r := range []string{"confirm", "net", "room/join", "room/admin", "../v1/confirm", "send/../confirm", ""} {
		if err := c.Call(ctx, r, nil, nil); !errors.Is(err, ErrRouteRefused) {
			t.Errorf("route %q: got %v, want a refusal", r, err)
		}
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for _, r := range rec.calls {
		if !allowed(r) {
			t.Errorf("the socket saw route %s, which is not on the list", r)
		}
	}
	if len(rec.calls) != len(Routes) {
		t.Errorf("socket saw %v, want each of %v once", rec.calls, Routes)
	}
}

// B3: the list never holds confirm, net, joins, room administration,
// level, or send with files.
func TestRouteListHasNoForbiddenRoute(t *testing.T) {
	for _, r := range Routes {
		for _, f := range Forbidden {
			if r == f {
				t.Errorf("route %s is on the allow-list and is forbidden", r)
			}
		}
		if strings.HasPrefix(r, "room/") || strings.HasPrefix(r, "net") {
			t.Errorf("route %s: no room or net route may be listed", r)
		}
	}
	// send without files: the request type has no field that could carry them.
	b, _ := json.Marshal(SendReq{Agent: "a", Text: "t", ReplyTo: "q"})
	for _, f := range []string{"files", "to", "thread", "choices", "replaces"} {
		if strings.Contains(string(b), `"`+f+`"`) {
			t.Errorf("send request carries %s: %s", f, b)
		}
	}
	ty := reflect.TypeOf(SendReq{})
	for i := 0; i < ty.NumField(); i++ {
		tag := strings.Split(ty.Field(i).Tag.Get("json"), ",")[0]
		switch tag {
		case "agent", "text", "reply_to", "reply_version", "client_ref":
		default:
			t.Errorf("send request has field %s, not one an answer needs", tag)
		}
	}
}

// B5: a home other users can enter is refused before dialing.
func TestClientRefusesOpenHome(t *testing.T) {
	home, rec := listen(t)
	if err := os.Chmod(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := New(home).Status(context.Background()); err == nil || !strings.Contains(err.Error(), "accessible to other users") {
		t.Fatalf("got %v, want a refusal of the home", err)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("dialed an open home: %v", rec.calls)
	}
}
