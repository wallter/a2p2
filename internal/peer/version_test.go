package peer

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/wire"
)

type versionH struct {
	countH
	told     atomic.Value
	stranger string
}

func (h *versionH) SharesRoom(key string) bool { return key != h.stranger }

func (h *versionH) OtherVersion(from string) { h.told.Store(from) }

func TestAPullOfAnotherWireVersionIsNotedOnBothSidesUntilOneWorks(t *testing.T) {
	t.Parallel()
	a, b := newPM(t, "a", true), newPM(t, "b", true)
	room := group(t, a, b)
	refused := func(what string, status int) {
		t.Helper()
		var pe *wire.PullError
		if _, err := b.pull(room, a, node.PullOpts{}); !errors.As(err, &pe) || pe.Status != status {
			t.Fatalf("%s: %v, want %d", what, err, status)
		}
		if !a.book.HasOtherVersion(b.node()) || !b.book.HasOtherVersion(a.node()) {
			t.Fatalf("after %s the listener notes %v and the caller %v, want both", what,
				a.book.HasOtherVersion(b.node()), b.book.HasOtherVersion(a.node()))
		}
	}
	b.cl.path = "/p/v4/pull"
	refused("a pull of version 4", 404)
	b.cl.path = pathPullV3
	a.h.busy.Store(true)
	refused("a pull over the rate", 429)
	a.h.busy.Store(false)
	b.mustPull(room, a, node.PullOpts{})
	if a.book.HasOtherVersion(b.node()) || b.book.HasOtherVersion(a.node()) {
		t.Fatalf("after a pull that worked the listener notes %v and the caller %v, want neither",
			a.book.HasOtherVersion(b.node()), b.book.HasOtherVersion(a.node()))
	}
}

func TestAStrangersPullOfAnotherWireVersionIsNotNoted(t *testing.T) {
	t.Parallel()
	a, c := newPM(t, "a", true), newPM(t, "c", true)
	h := &versionH{stranger: c.node()}
	c.book.Replace(a.node(), []string{serve(t, a.id, h, nil)}, time.Now())
	c.cl.path = "/p/v4/pull"
	var pe *wire.PullError
	if _, err := c.cl.Pull(bg, a.node(), opening()); !errors.As(err, &pe) || pe.Status != 404 {
		t.Fatalf("a stranger's pull of version 4: %v", err)
	}
	if h.told.Load() != nil {
		t.Fatal("a stranger's request left a note")
	}
}

// Machines from v0.19.0 to v0.21.1 still ask for /p/v3/secret/ (D228). They take
// a 404 as "not held there" and give up.
func TestARequestOfAnOlderMachineToTheSecretRouteGetsTheAnswerForAnUnknownRoute(t *testing.T) {
	t.Parallel()
	c, addr := keyClient(t, newID(t)), serve(t, newID(t), &countH{}, nil)
	ask := func(method, path string) (int, string) {
		t.Helper()
		var body io.Reader
		if method == http.MethodPut {
			body = strings.NewReader("hunter2")
		}
		q, err := http.NewRequestWithContext(bg, method, "https://"+addr+path, body)
		if err != nil {
			t.Fatal(err)
		}
		r, err := c.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		return r.StatusCode, string(b)
	}
	path := "/p/v3/secret/" + tRoom + "/" + strings.Repeat("b", 64) + "/" + strings.Repeat("0a", 16)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		code, body := ask(method, path)
		unknown, unknownBody := ask(method, "/p/v3/nope")
		if code != http.StatusNotFound || code != unknown || body != unknownBody {
			t.Errorf("%s: %d %q, an unknown route %d %q", method, code, body, unknown, unknownBody)
		}
	}
}

func TestTheRequestLogNamesTheRouteWithoutTheIdsBehindIt(t *testing.T) {
	t.Parallel()
	ids := tRoom + "/" + strings.Repeat("b", 64)
	for path, want := range map[string]string{
		"/p/v3/pull": "/p/v3/pull", "/p/v3/secret/" + ids: "/p/v3/secret", "/p/v3/files/" + ids: "/p/v3/files",
		"/": "/", "": "", "/" + strings.Repeat("x", 100): "/" + strings.Repeat("x", 63),
	} {
		if got := routeName(path); got != want {
			t.Errorf("%q: %q, want %q", path, got, want)
		}
	}
}
