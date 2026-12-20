package web

import (
	"bytes"
	"net/http"
	"os"
	"regexp"
	"testing"
)

func TestEveryMutatingAPIRouteRejectsCrossOriginAndSetsHeaders(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("web.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`mux\.(?:HandleFunc|Handle)\("POST (/api/[^"]+)"`)
	matches := re.FindAllSubmatch(src, -1)
	if len(matches) < 7 {
		t.Fatalf("expected at least 7 POST /api/* routes in web.go, found %d", len(matches))
	}

	e := setup(t)
	for _, m := range matches {
		route := string(m[1])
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
