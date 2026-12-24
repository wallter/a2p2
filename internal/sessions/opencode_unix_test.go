//go:build unix

package sessions

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

func opencodeAt(t *testing.T, url string, pid int) opencode {
	p := testPlaces(t, nil)
	write(t, filepath.Join(p.home, ".local/state/opencode/service.json"),
		fmt.Sprintf(`{"id":"i","version":"2.6.7","url":%q,"pid":%d,"password":"pw"}`, url, pid), 0o600)
	return opencode{p}
}

func opencodeServer(t *testing.T, h http.HandlerFunc) opencode {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return opencodeAt(t, srv.URL, os.Getpid())
}

func TestOpenCodeSessionsAndTheirStates(t *testing.T) {
	t.Parallel()
	now := time.Now()
	// As opencode 2.6.7 answered, without the fields a2p2 does not read.
	session := func(id string, used time.Time) string {
		return fmt.Sprintf(`{"id":%q,"cost":0,"model":{"id":"m","providerID":"p"},"time":{"created":%d,"updated":%d},"title":"T","location":{"directory":"/w"}}`,
			id, now.Add(-48*time.Hour).UnixMilli(), used.UnixMilli())
	}
	old := now.Add(-13 * time.Hour)
	answers := map[string]string{
		"/api/session/active": `{"ses_1":{"type":"running"},"ses_2":{"type":"running"},"ses_3":{"type":"running"},"ses_4":{"type":"running"}}`,
		"/api/session": "[" + strings.Join([]string{session("ses_1", now), session("ses_2", now), session("ses_3", old), session("ses_4", now),
			session("ses_5", now), session("ses_6", old)}, ",") + "]",
		"/api/session/ses_1/permission": `[]`, "/api/session/ses_1/form": `[]`,
		"/api/session/ses_2/permission": `[{"id":"per_1","sessionID":"ses_2","action":"shell","resources":["touch a"]}]`, "/api/session/ses_2/form": `[]`,
		"/api/session/ses_3/permission": `[]`, "/api/session/ses_3/form": `[{"id":"frm_1","title":"Questions","fields":[{"key":"q0","description":"Which colour?"}]}]`,
	}
	o := opencodeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if user, pw, _ := r.BasicAuth(); user != "opencode" || pw != "pw" || r.Method != http.MethodGet {
			t.Errorf("%s %s by %q", r.Method, r.URL, user)
		}
		if data, ok := answers[r.URL.Path]; ok {
			fmt.Fprintf(w, `{"data":%s}`, data)
			return
		}
		http.NotFound(w, r)
	})
	open, err := o.list(t.Context())
	if err != nil || len(open) != 5 {
		t.Fatalf("%+v %v", open, err)
	}
	for i, want := range []node.LiveSession{{State: node.SessionWorking}, {State: node.SessionPermission, Doing: "shell: touch a"},
		{State: node.SessionQuestion, Doing: "Which colour?"}, {State: node.SessionUnknown}, {State: node.SessionIdle}} {
		s := open[i]
		if s.State != want.State || s.Doing != want.Doing || s.ID != fmt.Sprintf("ses_%d", i+1) || s.Name != "T" || s.Folder != "/w" || s.Model != "m" || !s.ByFolder {
			t.Errorf("%+v, want %+v", s, want)
		}
	}
}

func TestOpenCodeThatDoesNotAnswerWellIsANote(t *testing.T) {
	t.Parallel()
	for name, h := range map[string]http.HandlerFunc{
		"garbage":  func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html>") },
		"no data":  func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "{}") },
		"password": func(w http.ResponseWriter, _ *http.Request) { http.Error(w, `{"data":{}}`, http.StatusUnauthorized) },
		"huge": func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, `{"data":{}, "x":"%s"}`, strings.Repeat("x", 2*maxBytes))
		},
		"elsewhere": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/other" {
				t.Error("followed a redirect")
			}
			http.Redirect(w, r, "/other", http.StatusFound)
		},
	} {
		if open, err := opencodeServer(t, h).list(t.Context()); err != errUnreadable || len(open) != 0 {
			t.Errorf("%s: %+v %v", name, open, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := opencodeServer(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }).list(ctx); err != errSlow {
		t.Errorf("hang: %v", err)
	}
	if _, err := (opencode{testPlaces(t, nil)}).list(t.Context()); err != errNotInstalled {
		t.Errorf("missing: %v", err)
	}
}

// The password goes only to the service that wrote the file.
func TestOpenCodesPasswordStaysWithItsService(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { t.Errorf("asked %s", r.URL) }))
	defer srv.Close()
	dead := exec.Command("/bin/sh", "-c", "exit 0")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := opencodeAt(t, srv.URL, dead.Process.Pid).list(t.Context()); err != errNotRunning {
		t.Errorf("a dead service: %v", err)
	}
	for _, url := range []string{"http://192.0.2.1:4096", "http://example.com", "https://127.0.0.1:1", "http://127.0.0.1@example.com", "file:///etc", "::"} {
		if _, err := opencodeAt(t, url, os.Getpid()).list(t.Context()); err != errUnreadable {
			t.Errorf("%s: %v", url, err)
		}
	}
}
