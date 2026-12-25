package web

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// The door for a phone (package door) changes nothing here.
func TestTheLocalPageTakesNothingOfTheDoor(t *testing.T) {
	t.Parallel()
	e := setup(t)
	ask := func(method, path, host string, header map[string]string) int {
		r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader("{}"))
		for k, v := range header {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		e.web.handler().ServeHTTP(w, r)
		return w.Code
	}
	const local = "127.0.0.1:7422"
	session := map[string]string{"Authorization": "Bearer " + tok, "Content-Type": "application/json", "Origin": "http://" + local}
	if c := ask("GET", "/api/state?check=1", local, session); c != 200 {
		t.Fatalf("the page itself: %d", c)
	}
	if c := ask("GET", "/", "box.example.ts.net", nil); c != 403 {
		t.Errorf("the name of the door: %d", c)
	}
	if c := ask("GET", "/", local, map[string]string{"Origin": "https://box.example.ts.net"}); c != 403 {
		t.Errorf("the origin of the door: %d", c)
	}
	if c := ask("GET", "/api/state", local, map[string]string{"Cookie": "__Host-a2p2_device=" + strings.Repeat("ab", 32)}); c != 401 {
		t.Errorf("the cookie of a device: %d", c)
	}
	for _, route := range []string{"POST /api/door", "POST /api/door/out", "GET /door.js", "GET /door.html"} {
		method, path, _ := strings.Cut(route, " ")
		if c := ask(method, path, local, session); c != 404 && c != 405 {
			t.Errorf("%s: %d", route, c)
		}
	}
}
