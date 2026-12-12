package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

// The page lists the files agents sent with nobody asked until the person
// has seen them, and sets per room whether they are asked first; both only
// with the page's exact Origin (D102).
func TestThePageListsFilesSentAloneAndSetsWhetherItAsksFirst(t *testing.T) {
	e, alice := setupFiles(t)
	p := filepath.Join(t.TempDir(), "log.txt")
	if err := os.WriteFile(p, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := e.s.SendFiles(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "the log"}, []string{p})
	if err != nil || w.State != node.RequestSent {
		t.Fatalf("%+v %v", w, err)
	}
	type file struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	type sent struct {
		Request string `json:"request"`
		Agent   string `json:"agent"`
		Message string `json:"message"`
		At      string `json:"at"`
		Files   []file `json:"files"`
	}
	list := func() []sent {
		t.Helper()
		var st struct {
			Sent []sent `json:"sent"`
		}
		if c, b := e.do(t, "GET", "/api/state", nil, nil); c != 200 || json.Unmarshal(b, &st) != nil || st.Sent == nil {
			t.Fatalf("state: %d %s", c, b)
		}
		return st.Sent
	}
	xs := list()
	if len(xs) != 1 || xs[0].Request != w.Request || xs[0].Message != w.Message || xs[0].At == "" || len(xs[0].Files) != 1 || xs[0].Files[0] != (file{"log.txt", 4}) {
		t.Fatalf("sent: %+v", xs)
	}
	seen := map[string]any{"requests": []string{w.Request}}
	ask := map[string]any{"room": "team", "ask": true}
	for _, set := range []func(*http.Request){nil, func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:1") }} {
		if c, _ := e.do(t, "POST", "/api/sent/seen", seen, set); c == 200 || len(list()) != 1 {
			t.Fatal("marked as seen from elsewhere")
		}
		if c, _ := e.do(t, "POST", "/api/room-files", ask, set); c == 200 {
			t.Fatal("set from elsewhere")
		}
	}
	if c, b := e.do(t, "POST", "/api/sent/seen", seen, origin); c != 200 || len(list()) != 0 {
		t.Fatalf("seen: %d %s", c, b)
	}
	var f localapi.RoomFiles
	if c, b := e.do(t, "POST", "/api/room-files", ask, origin); c != 200 || json.Unmarshal(b, &f) != nil || !f.Ask || f.Mode != "carry" {
		t.Fatalf("ask first: %d %s", c, b)
	}
	if w, err := e.s.SendFiles(e.ctx, node.SendInput{Agent: alice, Room: "team", Text: "again"}, []string{p}); err != nil || w.State != "waiting" {
		t.Fatalf("%+v %v", w, err)
	}
	if c, b := e.do(t, "POST", "/api/room-files", map[string]any{"room": "team", "ask": false}, origin); c != 200 || json.Unmarshal(b, &f) != nil || f.Ask {
		t.Fatalf("ask no more: %d %s", c, b)
	}
}
