package web

import (
	"bytes"
	"net/http"
	"testing"
)

func TestEveryMutatingAPIRouteRejectsCrossOriginAndSetsHeaders(t *testing.T) {
	e := setup(t)
	routes := []string{
		"/api/send",
		"/api/seen",
		"/api/ack",
		"/api/confirm",
		"/api/permission/dismiss",
		"/api/sent/seen",
		"/api/room-files",
	}
	for _, route := range routes {
		t.Run("cross-origin "+route, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, e.srv.URL+route, bytes.NewReader([]byte(`{}`)))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+tok)
			req.Header.Set("Origin", "https://evil.example")
			req.Header.Set("Content-Type", "application/json")
			resp, err := e.srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("[ARCH: web-origin-guard] POST %s with cross-origin Origin returned %d, want 403. Why: mutating loopback API routes must enforce exact-Origin CSRF protection. Fix: route through sv.api(...) / origin check.", route, resp.StatusCode)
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
