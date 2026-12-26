package web

import (
	"bytes"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestEveryMutatingAPIRouteRejectsCrossOriginAndSetsHeaders(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("web.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`mux\.(?:HandleFunc|Handle)\("POST (/api/[^"]+)"`)
	var routes []string
	for _, m := range re.FindAllSubmatch(src, -1) {
		routes = append(routes, string(m[1]))
	}
	for _, c := range pageCalls {
		if post, ok := strings.CutPrefix(c.route, "POST "); ok {
			routes = append(routes, post)
		}
	}
	if len(routes) < 8 {
		t.Fatalf("expected at least 8 POST /api/* routes, found %d", len(routes))
	}

	e := setup(t)
	for _, route := range routes {
		t.Run("cross-origin "+route, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, e.srv.URL+route, bytes.NewReader([]byte(`{}`)))
			if err != nil {
				t.Fatal(err)
			}
			if route != "/api/session" {
				req.Header.Set("Authorization", "Bearer "+tok)
			}
			req.Header.Set("Origin", "https://evil.example")
			req.Header.Set("Content-Type", "application/json")
			resp, err := e.srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("[ARCH: web-origin-guard] POST %s with cross-origin Origin returned %d, want 403. Why: mutating loopback API routes must enforce exact-Origin CSRF protection. Fix: ensure Handler wraps mux in sv.guard and rejects foreign Origin.", route, resp.StatusCode)
			}
			for _, hdr := range [][2]string{
				{"X-Content-Type-Options", "nosniff"},
				{"Referrer-Policy", "no-referrer"},
				{"Cache-Control", "no-store"},
			} {
				if got := resp.Header.Get(hdr[0]); got != hdr[1] {
					t.Errorf("[ARCH: web-sec-headers] POST %s header %s = %q, want %q", route, hdr[0], got, hdr[1])
				}
			}
			if resp.Header.Get("Content-Security-Policy") == "" {
				t.Errorf("[ARCH: web-sec-headers] POST %s missing Content-Security-Policy header", route)
			}
		})
		if route == "/api/session" {
			continue
		}
		t.Run("missing-bearer "+route, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, e.srv.URL+route, bytes.NewReader([]byte(`{}`)))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Origin", e.srv.URL)
			resp, err := e.srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("[ARCH: web-bearer-guard] POST %s without Bearer token returned %d, want 401.", route, resp.StatusCode)
			}
		})
	}
}

func TestThePageAnswersAtAnyLoopbackAddressButNotAtANameOrAnOutsideAddress(t *testing.T) {
	t.Parallel()
	e := setup(t)
	for host, want := range map[string]int{
		"127.0.0.2:47410": 200, "127.1.2.3": 200, "[::1]:47410": 200, "localhost:47410": 200,
		"evil.example": 403, "127.0.0.1.evil.example": 403, "192.168.1.5:47410": 403, "0.0.0.0:47410": 403,
	} {
		if c, b := e.do(t, "GET", "/api/state", nil, func(r *http.Request) { r.Host = host }); c != want {
			t.Errorf("Host %q: %d, want %d: %s", host, c, want, b)
		}
	}
}
