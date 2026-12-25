// Package web serves the page for the person of this computer on a loopback
// address: the plain files of static and the JSON routes under /api that they
// call. web.go holds the routes and their guards, calls.go the calls of the local
// API that the page may make, state.go what the page polls, actions.go what the
// person does, remote.go the calls to other computers, download.go the files,
// session.go the sign-in. Package door serves the same files to a phone, with
// remote.go as its only calls.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/prompts"
	"github.com/wallter/a2p2/internal/remote"
)

//go:embed static
var assets embed.FS

const maxBody = 64 << 10

// RunHeader names the run of the daemon that answered.
const RunHeader = "A2P2-Run"

const maxSnapshots = 4

type server struct {
	fileHook func(stage, path string)
	s        *node.Surface
	ss       *Sessions
	snapSem  chan struct{}
	// looks spares the polls of the page a walk of the unread mail when
	// nothing changed.
	looks node.PageMemo
	// others are the computers that can be controlled from here.
	others *remote.Computers
	// board holds the open permission prompts.
	board *prompts.Board
}

func sameOrigin(r *http.Request) bool { return r.Header.Get("Origin") == "http://"+r.Host }

func Handler(s *node.Surface, ss *Sessions, others *remote.Computers, board *prompts.Board) http.Handler {
	return (&server{s: s, ss: ss, others: others, board: board, snapSem: make(chan struct{}, maxSnapshots)}).handler()
}

func (sv *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", Files(mux))
	mux.HandleFunc("POST /api/session", sv.session)
	mux.HandleFunc("GET /api/state", sv.api(sv.state))
	mux.HandleFunc("GET /api/writers", sv.api(sv.writers))
	mux.HandleFunc("POST /api/seen", sv.api(sv.seen))
	mux.HandleFunc("POST /api/ack", sv.api(sv.ack))
	mux.HandleFunc("POST /api/sent/seen", sv.api(sv.seenSent))
	mux.HandleFunc("POST /api/answer", sv.api(sv.answerPrompt))
	mux.HandleFunc("GET /api/file", sv.raw(sv.file))
	mux.HandleFunc("GET /api/remote", sv.api(sv.computers))
	mux.HandleFunc("GET /api/remote/{computer}/{op}", sv.api(sv.elsewhere))
	mux.HandleFunc("POST /api/remote/{computer}/{op}", sv.api(sv.elsewhere))
	calls := localapi.Calls(sv.s, localapi.Info{})
	for _, c := range pageCalls {
		mux.HandleFunc(c.route, sv.api(sv.listed(c, calls[c.call])))
	}
	return sv.guard(mux)
}

// Files serves the plain files of the page on mux and returns what serves the
// page itself.
func Files(mux *http.ServeMux) (index http.HandlerFunc) {
	files, _ := assets.ReadDir("static")
	for _, f := range files {
		if f.Name() != "index.html" {
			mux.HandleFunc("GET /"+f.Name(), static(f.Name()))
		}
	}
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	return static("index.html")
}

func static(file string) http.HandlerFunc {
	b, _ := assets.ReadFile("static/" + file)
	ct := map[string]string{".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml"}[path.Ext(file)]
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", ct+"; charset=utf-8")
		w.Write(b)
	}
}

// Headers sets what every answer to a browser carries.
func Headers(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
}

func (sv *server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Headers(w)
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = strings.Trim(r.Host, "[]")
		}

		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && !sameOrigin(r) {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (sv *server) allowed(w http.ResponseWriter, r *http.Request) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	run, valid := "", false
	if ok {
		run, valid = sv.ss.runOf(got)
	}
	if !valid {
		WriteJSON(w, 401, map[string]string{"error": "missing or invalid token; run `a2p2 ui` for a fresh link"})
		return false
	}
	w.Header().Set(RunHeader, run)
	sv.board.PageUsed()
	if r.Method == http.MethodPost {
		return JSONBody(w, r)
	}
	return true
}

// JSONBody bounds the body of a POST and refuses one that is not JSON.
func JSONBody(w http.ResponseWriter, r *http.Request) bool {
	if mt, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); strings.TrimSpace(strings.ToLower(mt)) != "application/json" {
		WriteJSON(w, 415, map[string]string{"error": "content-type must be application/json"})
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	return true
}

func (sv *server) api(fn func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !sv.allowed(w, r) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		v, err := fn(r.WithContext(ctx))
		if err != nil {
			WriteErr(w, r, err)
			return
		}
		WriteJSON(w, 200, v)
	}
}

func (sv *server) raw(fn func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !sv.allowed(w, r) {
			return
		}
		if err := fn(w, r); err != nil {
			WriteErr(w, r, err)
		}
	}
}

// What the page shows for a failure that is not the person's to correct.
const (
	internalErrorText = "a2p2 could not do this (internal error). Try again; if it keeps failing, " +
		"run `a2p2 doctor` and look in daemon.log in a2p2's home directory."
	tooSlowText = "the a2p2 daemon took too long to answer. Try again; if it keeps happening, " +
		"run `a2p2 doctor` and look in daemon.log in a2p2's home directory."
	givenUpText = "the request ended before a2p2 could answer it; try again"
)

func WriteErr(w http.ResponseWriter, r *http.Request, err error) {
	ue, refused := node.AsUserError(err)
	var mbe *http.MaxBytesError
	var other *remote.Refused
	switch {
	case errors.As(err, &other):
		WriteJSON(w, otherStatus(other.Code), map[string]string{"error": other.Msg, "code": other.Code})
	case refused:
		WriteJSON(w, 400, map[string]string{"error": ue.Msg})
	case errors.As(err, &mbe):
		WriteJSON(w, 413, map[string]string{"error": "request too large"})
	case r.Context().Err() != nil || errors.Is(err, context.Canceled):
		// The browser gave up or the daemon is stopping: not a fault to log.
		WriteJSON(w, 503, map[string]string{"error": givenUpText})
	case errors.Is(err, context.DeadlineExceeded):
		logErr(r, err)
		WriteJSON(w, 503, map[string]string{"error": tooSlowText})
	default:
		logErr(r, err)
		WriteJSON(w, 500, map[string]string{"error": internalErrorText})
	}
}

// logErr records a failed request by its path alone: the query, the headers and
// the body can hold what a person wrote or a session token.
func logErr(r *http.Request, err error) {
	slog.Error("page", "path", r.URL.Path, "err", localapi.Scrub(err))
}

func WriteJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

var errBody = &node.UserError{Msg: "bad JSON body"}

// Decode reads a body that holds one JSON value and nothing more, so that the
// limit counts for all of it before anything is done.
func Decode(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	err := d.Decode(v)
	if err == nil {
		if _, err = d.Token(); err == io.EOF {
			return nil
		}
	}
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return err
	}
	return errBody
}
