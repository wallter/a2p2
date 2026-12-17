// Package localapi is the daemon's API for processes on the same machine:
// JSON over HTTP over a Unix socket (PROTOCOL section 7). Access to
// the socket is the only credential; see "Trust and access" in SECURITY.md.
// Every call is one call into node.Surface.
//
// This file holds the machinery every call uses — the body limit, the
// error shape, the mux and handle; the request and response types are
// in types.go.
package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/node"
)

// maxBody bounds a request body. localReadTimeout bounds how long reading and
// decoding a local API JSON request body may take; cleared immediately after
// decode so long-running waits (inbox --wait, wait) are unaffected.
const maxBody = 256 << 10

var localReadTimeout = 15 * time.Second

// Time renders a time as PROTOCOL section 0 does; zero is empty.
func Time(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// Info is daemon-level state the API reports but does not own.
type Info struct {
	Version string
	// UIURL gives the page's address with a new one-time code; nil when
	// the daemon serves no page. UIFault then says why the page is off,
	// when the daemon could not listen for it: the ui call is refused
	// with the reason, and status carries it.
	UIURL   func() string
	UIFault string
	PID     int
	Stop    func() // asks the daemon to shut down
	// Uses keeps the count of unattended --person uses; the daemon makes
	// one for its process, so it outlives a run. Nil: Handler makes one.
	Uses *PersonUses
}

// PersonUses counts the uses of --person away from a terminal or in an
// agent's shell, in memory.
type PersonUses struct {
	mu   sync.Mutex
	last Unattended
}

func (p *PersonUses) add(command string, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = Unattended{Count: p.last.Count + 1, Last: Time(at), Command: command}
}

func (p *PersonUses) get() *Unattended {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last.Count == 0 {
		return nil
	}
	u := p.last
	return &u
}

// apiError is every refusal: the sentence, a code from node.ErrorCodes and
// whether repeating the same call later may succeed (PROTOCOL 7).
type apiError struct {
	Error     string `json:"error"`
	Code      string `json:"code"`
	Retryable bool   `json:"retryable"`
}

// DaemonStoppedText is the answer to a call, usually a wait, that the
// daemon stopping or restarting cut short.
const DaemonStoppedText = "the a2p2 daemon stopped while waiting; run the command again"

func refusal(msg, code string) apiError { return apiError{msg, code, node.Retryable(code)} }

// StartingOrStopping answers local API calls while no run can serve them.
func StartingOrStopping(w http.ResponseWriter) {
	writeJSON(w, http.StatusServiceUnavailable, refusal("the a2p2 daemon is starting or stopping. Try again", node.ErrorUnavailable))
}

// route is the mux a handler is added to, with what it does for a request
// that names an agent: the call is the agent's activity (D77).
type route struct {
	*http.ServeMux
	active func(agent string)
}

// agentOf is the value of req's string field Agent, if it has one.
func agentOf(req any) string {
	v := reflect.ValueOf(req)
	if v.Kind() != reflect.Struct {
		return ""
	}
	if f := v.FieldByName("Agent"); f.IsValid() && f.Kind() == reflect.String {
		return f.String()
	}
	return ""
}

func handle[Req, Resp any](mux *route, name string, fn func(context.Context, Req) (Resp, error)) {
	mux.HandleFunc("POST "+Prefix+name, func(w http.ResponseWriter, r *http.Request) {
		var req Req
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Now().Add(localReadTimeout))
		body := http.MaxBytesReader(w, r.Body, maxBody)
		err := json.NewDecoder(body).Decode(&req)
		if err != nil && !errors.Is(err, io.EOF) {
			w.Header().Set("Connection", "close")
			writeJSON(w, http.StatusBadRequest, refusal("bad request: "+err.Error(), node.ErrorInvalid))
			return
		}
		_ = rc.SetReadDeadline(time.Time{})
		if who := agentOf(req); who != "" && mux.active != nil {
			mux.active(who)
		}
		resp, err := fn(r.Context(), req)
		var ue *node.UserError
		switch {
		case errors.As(err, &ue):
			writeJSON(w, http.StatusBadRequest, refusal(ue.Msg, ue.CodeOf()))
		case errors.Is(err, context.Canceled):
			// The request's context ends when the daemon stops or restarts
			// (or the caller hangs up, and then nobody reads this): a wait
			// was cut short, and the same call can be made again.
			writeJSON(w, http.StatusServiceUnavailable, refusal(DaemonStoppedText, node.ErrorUnavailable))
		case err != nil:
			msg := scrub(err)
			slog.Error("local api", "call", name, "err", msg)
			writeJSON(w, http.StatusInternalServerError, refusal("internal error: "+msg, node.ErrorInternal))
		default:
			writeJSON(w, http.StatusOK, resp)
		}
	})
}

// scrub is an internal error as the log and the answer give it: a file
// system error is only its operation and its cause (as "open: permission
// denied"), never the path it was about, which may name a person's file.
func scrub(err error) string {
	var pe *fs.PathError
	var le *os.LinkError
	var se *os.SyscallError
	switch {
	case errors.As(err, &pe):
		return pe.Op + ": " + pe.Err.Error()
	case errors.As(err, &le):
		return le.Op + ": " + le.Err.Error()
	case errors.As(err, &se):
		return se.Syscall + ": " + se.Err.Error()
	}
	return err.Error()
}

// writeJSON writes v as one line of JSON. Text is written as it is: '<',
// '>' and '&' are not escaped, since no reader treats it as markup.
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	reply := &replyWriter{w: w, code: code}
	enc := core.NewJSONEncoder(reply)
	if err := enc.Encode(v); err != nil && reply.code != 0 {
		// Marshaling failed before any bytes were written.
		if code == http.StatusOK {
			code = http.StatusInternalServerError
		}
		w.WriteHeader(code)
	}
}

// The encoder normally writes the entire line at once. Tell the client
// its size before sending it, without buffering another copy here. If a
// future encoder splits the line, let net/http frame the response.
type replyWriter struct {
	w    http.ResponseWriter
	code int
}

func (r *replyWriter) Write(p []byte) (int, error) {
	if r.code != 0 {
		if len(p) > 0 && p[len(p)-1] == '\n' {
			r.w.Header().Set("Content-Length", strconv.Itoa(len(p)))
		}
		r.w.WriteHeader(r.code)
		r.code = 0
	}
	return r.w.Write(p)
}

func userErr(msg string) error { return &node.UserError{Msg: msg} }

// waitOf checks a wait in milliseconds (at most 120,000).
func waitOf(ms int64) (time.Duration, error) {
	if ms < 0 || ms > node.MaxWait.Milliseconds() {
		return 0, userErr("wait_ms is 0 to 120000")
	}
	return time.Duration(ms) * time.Millisecond, nil
}
