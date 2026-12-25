package door

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/web"
)

//go:embed static
var assets embed.FS

const (
	callTimeout = 10 * time.Second
	// maxAtOnce bounds the calls of one device under way at a time.
	maxAtOnce = 16
)

// handler is everything that can be reached through the door. The local page's
// own calls are not here: a phone uses this computer as the page uses another
// one, through remote.Ops.
func (d *Door) handler(set node.Door) http.Handler {
	mux := http.NewServeMux()
	index := web.Files(mux)
	mux.HandleFunc("GET /{$}", d.page(index))
	mux.HandleFunc("GET /door.js", file("door.js", "text/javascript"))
	mux.HandleFunc("GET /door.css", file("door.css", "text/css"))
	mux.HandleFunc("POST /api/door", d.signin)
	mux.HandleFunc("POST /api/session", d.session)
	mux.HandleFunc("POST /api/door/out", d.signout)
	mux.HandleFunc("GET /api/state", d.signedIn(d.check))
	mux.HandleFunc("GET /api/remote", d.signedIn(d.computers))
	mux.HandleFunc("GET /api/remote/{computer}/{op}", d.signedIn(d.do))
	mux.HandleFunc("POST /api/remote/{computer}/{op}", d.signedIn(d.do))
	return d.guard(set, mux)
}

func file(name, kind string) http.HandlerFunc {
	b, _ := assets.ReadFile("static/" + name)
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", kind+"; charset=utf-8")
		_, _ = w.Write(b)
	}
}

// page gives the page to a device that is signed in, always as that of a named
// computer, and the sign-in to any other.
func (d *Door) page(index http.HandlerFunc) http.HandlerFunc {
	signin := file("door.html", "text/html")
	return func(w http.ResponseWriter, r *http.Request) {
		_, ok, err := d.o.Surface.Device(r.Context(), secretOf(r))
		switch {
		case err != nil:
			web.WriteErr(w, r, err)
		case !ok:
			signin(w, r)
		case r.URL.Query().Get("computer") == "":
			http.Redirect(w, r, "/?computer="+url.QueryEscape(d.o.Surface.MachineID()), http.StatusSeeOther)
		default:
			index(w, r)
		}
	}
}

// check answers the page's question whether the same daemon still answers.
func (d *Door) check(r *http.Request, _ node.Device) (any, error) {
	if r.URL.Query().Get("check") != "1" {
		return nil, &node.UserError{Msg: "the page of the door asks for the operations of a computer"}
	}
	return map[string]string{"run": d.run}, nil
}

func (d *Door) computers(r *http.Request, dev node.Device) (any, error) {
	return localapi.ComputersOf(d.o.Remote.List(r.Context(), dev.May, r.URL.Query().Get("again") == "1")), nil
}

func (d *Door) do(r *http.Request, dev node.Device) (any, error) {
	q, err := web.RemoteRequest(r)
	if err != nil {
		return nil, err
	}
	out, err := d.o.Remote.Do(r.Context(), dev.ID, r.PathValue("computer"), q)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(out), nil
}

var errEnded = errors.New("the permission of the device ended")

// signedIn takes a call only with the cookie of a device and a token of the same
// device, asks for its grant each time, and ends the call when the grant ends.
func (d *Door) signedIn(fn func(*http.Request, node.Device) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		who, id, ok := d.tokens.device(r)
		if !ok {
			signedOut(w)
			return
		}
		ctx, end := context.WithCancelCause(r.Context())
		defer end(nil)
		done, ok := d.live.begin(id, end) // before the grant is read, so that no end is missed
		if !ok {
			web.WriteJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many requests at once; try again"})
			return
		}
		defer done()
		dev, ok, err := d.o.Surface.Device(ctx, who)
		if err != nil {
			web.WriteErr(w, r, err)
			return
		}
		if !ok || dev.ID != id {
			signedOut(w)
			return
		}
		// Here a face, finger or PIN would be asked for before an operation that
		// needs remote.Approve; until then no device gets that right (D234).
		if r.Method == http.MethodPost && !web.JSONBody(w, r) {
			return
		}
		ctx, cancel := context.WithDeadlineCause(ctx, dev.Until, errEnded)
		defer cancel()
		ctx, cancel = context.WithTimeout(ctx, callTimeout)
		defer cancel()
		v, err := fn(r.WithContext(ctx), dev)
		switch {
		case context.Cause(ctx) == errEnded:
			signedOut(w)
		case err != nil:
			web.WriteErr(w, r, err)
		default:
			w.Header().Set(web.RunHeader, d.run)
			web.WriteJSON(w, 200, v)
		}
	}
}

// live are the calls under way, by the grant of their device.
type live struct {
	mu    sync.Mutex
	calls map[string]map[*context.CancelCauseFunc]bool
}

func (l *live) begin(device string, end context.CancelCauseFunc) (done func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.calls[device]) >= maxAtOnce {
		return nil, false
	}
	if l.calls == nil {
		l.calls = map[string]map[*context.CancelCauseFunc]bool{}
	}
	if l.calls[device] == nil {
		l.calls[device] = map[*context.CancelCauseFunc]bool{}
	}
	l.calls[device][&end] = true
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if delete(l.calls[device], &end); len(l.calls[device]) == 0 {
			delete(l.calls, device)
		}
	}, true
}

// GrantsChanged ends the calls under way of devices that may do nothing any
// more. It does not block.
func (d *Door) GrantsChanged() {
	d.live.mu.Lock()
	var devices []string
	for id := range d.live.calls {
		devices = append(devices, id)
	}
	d.live.mu.Unlock()
	if len(devices) == 0 {
		return
	}
	go func() {
		for _, id := range devices {
			if may, err := d.o.Surface.RemoteRights(d.ctx, id); err != nil || len(may) > 0 {
				continue
			}
			d.live.mu.Lock()
			for end := range d.live.calls[id] {
				(*end)(errEnded)
			}
			d.live.mu.Unlock()
		}
	}()
}
