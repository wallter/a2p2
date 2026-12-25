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
	"github.com/wallter/a2p2/internal/remote"
	"github.com/wallter/a2p2/internal/sessions"
)

type Empty struct{}

const maxBody = 256 << 10

var localReadTimeout = 15 * time.Second

func Time(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

type Info struct {
	Version string

	UIURL   func() string
	UIFault string
	PID     int
	Stop    func()
	// Computers are those that can be controlled from here; nil: none.
	Computers *remote.Computers
	Door      Door
	// Claude takes the permission prompts from the hook of Claude Code; nil: none.
	Claude *sessions.ClaudePrompts
	// Database is the path of the database.
	Database string

	Uses *PersonUses
}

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

type apiError struct {
	Error     string `json:"error"`
	Code      string `json:"code"`
	Retryable bool   `json:"retryable"`
}

const DaemonStoppedText = "the a2p2 daemon stopped while waiting; run the command again"

func refusal(msg, code string) apiError { return apiError{msg, code, node.Retryable(code)} }

func StartingOrStopping(w http.ResponseWriter) {
	writeJSON(w, http.StatusServiceUnavailable, refusal("the a2p2 daemon is starting or stopping. Try again", node.ErrorUnavailable))
}

// Call runs one call of the local API. decode fills in the request, a pointer.
type Call func(ctx context.Context, decode func(req any) error) (any, error)

// CallTable is every call by its name. Whoever serves one brings the way in:
// the limits, the checks and the form of an error are not the call's.
type CallTable map[string]Call

func handle[Req, Resp any](calls CallTable, name string, fn func(context.Context, Req) (Resp, error)) {
	calls[name] = func(ctx context.Context, decode func(any) error) (any, error) {
		var req Req
		if err := decode(&req); err != nil {
			return nil, err
		}
		return fn(ctx, req)
	}
}

func agentOf(req any) string {
	v := reflect.Indirect(reflect.ValueOf(req))
	if v.Kind() != reflect.Struct {
		return ""
	}
	if f := v.FieldByName("Agent"); f.IsValid() && f.Kind() == reflect.String {
		return f.String()
	}
	return ""
}

// ofWatcher reports whether a program made the call that watches for the
// agent's mail and may run without the agent: the wake hook or an adapter's
// wait (D205), and the report that follows such a call.
func ofWatcher(req any) bool {
	switch r := req.(type) {
	case *MailReq:
		return r.Signal || r.Hook
	case *ReportedReq:
		return true
	}
	return false
}

// serve is a call as the socket offers it. active hears which agent made it.
func serve(name string, call Call, active func(agent string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := call(r.Context(), func(req any) error {
			rc := http.NewResponseController(w)
			_ = rc.SetReadDeadline(time.Now().Add(localReadTimeout))
			err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(req)
			if err != nil && !errors.Is(err, io.EOF) {
				w.Header().Set("Connection", "close")
				return &node.UserError{Code: node.ErrorInvalid, Msg: "bad request: " + err.Error()}
			}
			_ = rc.SetReadDeadline(time.Time{})
			if who := agentOf(req); who != "" && !ofWatcher(req) {
				active(who)
			}
			return nil
		})
		ue, refused := node.AsUserError(err)
		switch {
		case refused:
			writeJSON(w, http.StatusBadRequest, refusal(ue.Msg, ue.CodeOf()))
		case err != nil && r.Context().Err() != nil:
			slog.Debug("local api: the request ended before its answer", "call", name, "cause", context.Cause(r.Context()))
			writeJSON(w, http.StatusServiceUnavailable, refusal(DaemonStoppedText, node.ErrorUnavailable))
		case errors.Is(err, context.Canceled):

			writeJSON(w, http.StatusServiceUnavailable, refusal(DaemonStoppedText, node.ErrorUnavailable))
		case err != nil:
			msg := Scrub(err)
			slog.Error("local api", "call", name, "err", msg)
			writeJSON(w, http.StatusInternalServerError, refusal("internal error: "+msg, node.ErrorInternal))
		default:
			writeJSON(w, http.StatusOK, resp)
		}
	}
}

// Scrub is the text of an error for a log, without the file names of a
// filesystem error.
func Scrub(err error) string {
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

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	reply := &replyWriter{w: w, code: code}
	enc := core.NewJSONEncoder(reply)
	if err := enc.Encode(v); err != nil && reply.code != 0 {

		if code == http.StatusOK {
			code = http.StatusInternalServerError
		}
		w.WriteHeader(code)
	}
}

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

func waitOf(ms int64) (time.Duration, error) {
	if ms < 0 || ms > node.MaxWait.Milliseconds() {
		return 0, userErr("wait_ms is 0 to 120000")
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// settleOf checks before it converts: a huge count would wrap to a small time.
func settleOf(ms int64) (time.Duration, error) {
	if ms < 0 || ms > node.MaxSettle.Milliseconds() {
		return 0, userErr("settle_ms is 0 to 300000")
	}
	return time.Duration(ms) * time.Millisecond, nil
}
