package sessions

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/wallter/a2p2/internal/node"
)

// opencode asks the background service that the sessions of a terminal share,
// over its documented HTTP API (tried with 2.6.7). The service writes its
// address and password into a file of the user's; the place of that file was
// seen, not documented. A session with --standalone has a server of its own.
type opencode struct{ p places }

// The API does not say whether a session that rests is still open somewhere.
const openCodeRecent = 12 * time.Hour

func (opencode) name() string { return "opencode" }

func (o opencode) list(ctx context.Context) ([]node.LiveSession, error) {
	state := o.p.getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(state) {
		state = filepath.Join(o.p.home, ".local/state")
	}
	dir := filepath.Join(state, "opencode")
	if _, err := os.Stat(dir); err != nil {
		return nil, errNotInstalled
	}
	b, err := os.ReadFile(filepath.Join(dir, "service.json"))
	if err != nil {
		return nil, errNotRunning
	}
	var at struct {
		URL, Password string
		PID           int
	}
	if json.Unmarshal(b, &at) != nil {
		return nil, errUnreadable
	}
	// The password goes to nothing but the service: not to what took the port
	// of one that died, and not to another computer.
	if !running(at.PID) {
		return nil, errNotRunning
	}
	if !loopback(at.URL) {
		return nil, errUnreadable
	}
	open, err := (&openCodeAPI{at.URL, at.Password, &http.Client{
		Transport:     &http.Transport{MaxIdleConns: 1, IdleConnTimeout: time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       askFor,
	}}).sessions(ctx, time.Now())
	if ctx.Err() != nil {
		err = errSlow
	}
	return open, err
}

func running(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	return err == nil && p.Signal(syscall.Signal(0)) == nil
}

func loopback(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" || u.User != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
}

type openCodeAPI struct {
	base, password string
	hc             *http.Client
}

// get reads the field data of an answer.
func (a *openCodeAPI) get(ctx context.Context, path string, data any) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(a.base, "/")+path, nil)
	if err != nil {
		return errUnreadable
	}
	r.SetBasicAuth("opencode", a.password)
	res, err := a.hc.Do(r)
	if err != nil {
		return errNotRunning
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	var in struct{ Data json.RawMessage }
	if err != nil || res.StatusCode != http.StatusOK || len(b) > maxBytes || json.Unmarshal(b, &in) != nil || json.Unmarshal(in.Data, data) != nil {
		return errUnreadable
	}
	return nil
}

func (a *openCodeAPI) sessions(ctx context.Context, now time.Time) ([]node.LiveSession, error) {
	var active map[string]struct{}
	if err := a.get(ctx, "/api/session/active", &active); err != nil {
		return nil, err
	}
	var all []struct {
		ID, Title string
		Model     struct{ ID string }
		Location  struct{ Directory string }
		Time      struct{ Created, Updated float64 }
	}
	if err := a.get(ctx, "/api/session?parentID=null&archived=false&order=desc&limit=100", &all); err != nil {
		return nil, err
	}
	var out []node.LiveSession
	for _, x := range all {
		_, busy := active[x.ID]
		if x.ID == "" || !busy && now.Sub(fromMillis(x.Time.Updated)) > openCodeRecent {
			continue
		}
		s := node.LiveSession{ID: x.ID, Folder: x.Location.Directory, Name: x.Title, Model: x.Model.ID, Started: fromMillis(x.Time.Created),
			State: node.SessionIdle, ByFolder: true}
		if busy {
			s.State, s.Doing = a.busy(ctx, x.ID)
		}
		out = append(out, s)
	}
	return out, nil
}

// busy tells a session that works from one that waits for the person.
func (a *openCodeAPI) busy(ctx context.Context, id string) (node.SessionState, string) {
	at := "/api/session/" + url.PathEscape(id)
	var asks []struct {
		Action    string
		Resources []string
	}
	var forms []struct {
		Title  string
		Fields []struct{ Description string }
	}
	if a.get(ctx, at+"/permission", &asks) != nil || a.get(ctx, at+"/form", &forms) != nil {
		return node.SessionUnknown, ""
	}
	switch {
	case len(asks) > 0:
		return node.SessionPermission, asks[0].Action + ": " + strings.Join(asks[0].Resources, " ")
	case len(forms) > 0:
		if f := forms[0].Fields; len(f) > 0 && f[0].Description != "" {
			return node.SessionQuestion, f[0].Description
		}
		return node.SessionQuestion, forms[0].Title
	}
	return node.SessionWorking, ""
}
