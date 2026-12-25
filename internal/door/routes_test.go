package door

import (
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/wallter/a2p2/internal/remote"
)

// localRoutes reads every route of the local page from its source.
func localRoutes(t *testing.T) []string {
	t.Helper()
	var out []string
	for file, route := range map[string]string{"web.go": `mux\.HandleFunc\("([A-Z]+ /[^"]*)"`, "calls.go": `\{route: "([^"]+)"`} {
		src, err := os.ReadFile("../web/" + file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(route).FindAllStringSubmatch(string(src), -1) {
			out = append(out, m[1])
		}
	}
	for _, must := range []string{"POST /api/confirm", "POST /api/room-files", "POST /api/permission/dismiss", "POST /api/ack", "POST /api/send", "GET /api/file"} {
		if !slices.Contains(out, must) {
			t.Fatalf("%s is not among the routes read: %v", must, out)
		}
	}
	return out
}

func TestNoCallOfTheLocalPageIsReachedThroughTheDoor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p, _ := e.signedIn("see", "write")
	// What the door has too, each its own: the plain page, a token for the
	// cookie, the question whether the daemon answers, and the closed list.
	shared := []string{"GET /{$}", "GET /", "GET /favicon.ico", "POST /api/session", "GET /api/state", "GET /api/remote",
		"GET /api/remote/{computer}/{op}", "POST /api/remote/{computer}/{op}"}
	for _, route := range localRoutes(t) {
		method, path, _ := strings.Cut(route, " ")
		if slices.Contains(shared, route) {
			continue
		}
		for _, m := range []string{method, "GET", "POST"} {
			if c, b := p.do(m, path, map[string]any{}); c != http.StatusNotFound && c != http.StatusMethodNotAllowed {
				t.Errorf("%s %s answers %d %s", m, path, c, b)
			}
		}
	}
	if c, b := p.do("GET", "/api/state", nil); c != 400 || strings.Contains(b, "status") {
		t.Errorf("the state of the local page: %d %s", c, b)
	}
	for _, at := range []func(string) string{e.here, e.there} {
		for _, op := range []string{"confirm", "room/files", "room-files", "allow/device", "allow/stop", "remote/door", "net", "stop", "file", "Status"} {
			for _, m := range []string{"GET", "POST"} {
				if c, _ := p.do(m, at(op), map[string]any{"key": "k"}); c < 400 {
					t.Errorf("%s %s answers %d", m, at(op), c)
				}
			}
		}
		for _, op := range remote.Ops {
			m, body := "GET", any(nil)
			if op.Acts {
				m, body = "POST", map[string]any{"agent": "x"}
			}
			if op.Needs == remote.Write {
				body = map[string]any{"key": "k", "agent": "x"}
			}
			if c, b := p.do(m, at(op.Name)+"?agent=x", body); c != 400 || !strings.Contains(b, "cannot set") {
				t.Errorf("%s with a field it does not have: %d %s", op.Name, c, b)
			}
		}
	}
}

func TestAPhoneAnswersNoPrompt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p, _ := e.signedIn("see", "write")
	for _, at := range []func(string) string{e.here, e.there} {
		for m, op := range map[string]string{"GET": "prompts", "POST": "answer"} {
			var body any
			if m == "POST" {
				body = map[string]any{"id": "p1", "hash": "x", "verdict": "once"}
			}
			if c, b := p.do(m, at(op), body); c != http.StatusForbidden || !strings.Contains(b, "cannot be answered from a phone") {
				t.Errorf("%s: %d %s", op, c, b)
			}
		}
	}
	for _, q := range e.far.calls {
		if q.Op == "prompts" || q.Op == "answer" {
			t.Errorf("%s went out to the other computer", q.Op)
		}
	}
}
