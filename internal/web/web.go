package web

import (
	"context"
	"crypto/sha512"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
	"github.com/wallter/a2p2/internal/store"
)

//go:embed static
var assets embed.FS

const maxBody = 64 << 10

const runHeader = "A2P2-Run"

const maxSnapshots = 4

type server struct {
	fileHook func(stage, path string)
	s        *node.Surface
	ss       *Sessions
	snapSem  chan struct{}
	// looks spares the polls of the page a walk of the unread mail when
	// nothing changed.
	looks node.PageMemo
}

func sameOrigin(r *http.Request) bool { return r.Header.Get("Origin") == "http://"+r.Host }

func Handler(s *node.Surface, ss *Sessions) http.Handler {
	return (&server{s: s, ss: ss, snapSem: make(chan struct{}, maxSnapshots)}).handler()
}

func (sv *server) handler() http.Handler {
	mux := http.NewServeMux()
	for path, file := range map[string]string{"/": "index.html", "/escape.js": "escape.js", "/app.js": "app.js", "/workspace.js": "workspace.js", "/mentions.js": "mentions.js", "/mark.svg": "mark.svg", "/markdown.js": "markdown.js", "/style.css": "style.css"} {
		mux.HandleFunc("GET "+path, sv.static(file))
	}

	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("POST /api/session", sv.session)
	mux.HandleFunc("GET /api/state", sv.api(sv.state))
	mux.HandleFunc("GET /api/writers", sv.api(sv.writers))
	mux.HandleFunc("GET /api/history", sv.api(sv.history))
	mux.HandleFunc("GET /api/thread", sv.api(sv.thread))
	mux.HandleFunc("GET /api/trace", sv.api(sv.trace))
	mux.HandleFunc("POST /api/send", sv.api(sv.send))
	mux.HandleFunc("POST /api/seen", sv.api(sv.seen))
	mux.HandleFunc("POST /api/ack", sv.api(sv.ack))
	mux.HandleFunc("POST /api/confirm", sv.api(sv.confirm))
	mux.HandleFunc("POST /api/permission/dismiss", sv.api(sv.dismissPermission))
	mux.HandleFunc("POST /api/sent/seen", sv.api(sv.seenSent))
	mux.HandleFunc("GET /api/file", sv.raw(sv.file))
	mux.HandleFunc("POST /api/room-files", sv.api(sv.roomFiles))
	return sv.guard(mux)
}

func (sv *server) static(file string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && file == "index.html" {
			http.NotFound(w, r)
			return
		}
		b, _ := assets.ReadFile("static/" + file)
		ct := map[string]string{"html": "text/html", "js": "text/javascript", "css": "text/css", "svg": "image/svg+xml"}[file[strings.LastIndex(file, ".")+1:]]
		w.Header().Set("Content-Type", ct+"; charset=utf-8")
		w.Write(b)
	}
}

func (sv *server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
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
		writeJSON(w, 401, map[string]string{"error": "missing or invalid token; run `a2p2 ui` for a fresh link"})
		return false
	}
	w.Header().Set(runHeader, run)
	if r.Method == http.MethodPost {
		if mt, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); strings.TrimSpace(strings.ToLower(mt)) != "application/json" {
			writeJSON(w, 415, map[string]string{"error": "content-type must be application/json"})
			return false
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	}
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
			writeErr(w, r, err)
			return
		}
		writeJSON(w, 200, v)
	}
}

func (sv *server) raw(fn func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !sv.allowed(w, r) {
			return
		}
		if err := fn(w, r); err != nil {
			writeErr(w, r, err)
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

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	var ue *node.UserError
	var mbe *http.MaxBytesError
	switch {
	case errors.As(err, &ue):
		writeJSON(w, 400, map[string]string{"error": ue.Msg})
	case errors.As(err, &mbe):
		writeJSON(w, 413, map[string]string{"error": "request too large"})
	case r.Context().Err() != nil || errors.Is(err, context.Canceled):
		// The browser gave up or the daemon is stopping: not a fault to log.
		writeJSON(w, 503, map[string]string{"error": givenUpText})
	case errors.Is(err, context.DeadlineExceeded):
		logErr(r, err)
		writeJSON(w, 503, map[string]string{"error": tooSlowText})
	default:
		logErr(r, err)
		writeJSON(w, 500, map[string]string{"error": internalErrorText})
	}
}

// logErr records a failed request by its path alone: the query, the headers and
// the body can hold what a person wrote or a session token.
func logErr(r *http.Request, err error) {
	slog.Error("page", "path", r.URL.Path, "err", cleanError(err))
}

// cleanError drops the file names of a filesystem error, as the local API does.
func cleanError(err error) string {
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
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func decode(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return err
		}
		return &node.UserError{Msg: "bad JSON body"}
	}
	return nil
}

func entries(es []node.Entry, err error) (any, error) {
	out := make([]localapi.Entry, 0, len(es))
	for _, e := range es {
		out = append(out, localapi.EntryOf(e))
	}
	return map[string]any{"entries": out}, err
}

func (sv *server) state(r *http.Request) (any, error) {

	run, _ := sv.ss.runOf(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	query := r.URL.Query()
	if query.Get("check") == "1" {
		return map[string]string{"run": run}, nil
	}
	ctx := r.Context()
	in, err := sv.s.LookAtPage(ctx, &sv.looks, query.Get("room"))
	if err != nil {
		return nil, err
	}
	questions := in.Questions
	page, err := sv.s.PageStatus(ctx, questions)
	if err != nil {
		return nil, err
	}
	st := page.Status

	for i := range st.Agents {
		st.Agents[i].Cwd = ""
	}
	status := localapi.StatusOf(st, sv.s.Addrs(), localapi.Info{})
	status.Listeners, _ = sv.s.Listeners(st.Agents)
	out := map[string]any{"status": status, "run": run}
	out["agents_omitted"] = st.AgentsOmitted
	// The page applies node.AgentActive's rule itself, to activity it combines
	// from several places, so it takes the window from here.
	out["idle_after_s"] = int(node.IdleAfter / time.Second)
	out["room_activity"], out["human_mentions"] = page.RoomActivity, in.Mentions
	out["history_version"] = fmt.Sprintf("%d/%d", page.HistoryVersion, page.ExpiredThrough)
	unread := make([]localapi.Entry, 0, len(in.Entries))
	for _, e := range in.Entries {
		unread = append(unread, localapi.EntryOf(e))
	}
	alerts := []localapi.Alert{}
	for _, a := range page.Alerts {
		alerts = append(alerts, localapi.AlertOf(a))
	}
	requests := []localapi.Request{}
	for _, q := range page.Requests {
		requests = append(requests, localapi.RequestOf(q))
	}
	out["unread"], out["unread_counts"] = unread, in.Counts
	out["waiting"], out["alerts"], out["requests"] = in.Waiting, alerts, requests

	n := 0
	for i := range questions {
		if node.Asks(questions[i]) {
			n++
		}
	}
	asked := make([]localapi.Entry, 0, n)
	replies := make([]localapi.Entry, 0, len(questions)-n)
	for _, e := range questions {
		if node.Asks(e) {
			asked = append(asked, localapi.EntryOf(e))
		} else {
			replies = append(replies, localapi.EntryOf(e))
		}
	}
	out["questions"], out["replies"] = asked, replies

	if out["sent"], err = sv.sentAlone(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

func (sv *server) writers(r *http.Request) (any, error) {
	ws, err := sv.s.PageWriters(r.Context(), r.URL.Query().Get("room"))
	if err != nil {
		return nil, err
	}
	out := make([]localapi.Writer, 0, len(ws))
	for _, w := range ws {
		out = append(out, localapi.Writer{Agent: w.Agent, LastSeen: localapi.Time(w.Last), Listening: w.Listening})
	}
	return out, nil
}

func (sv *server) history(r *http.Request) (any, error) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	return entries(sv.s.History(r.Context(), sv.s.HumanID(), q.Get("room"), q.Get("before"), limit))
}

func (sv *server) thread(r *http.Request) (any, error) {
	return entries(sv.s.Thread(r.Context(), sv.s.HumanID(), r.URL.Query().Get("id"), ""))
}

func (sv *server) trace(r *http.Request) (any, error) {
	t, err := sv.s.Trace(r.Context(), r.URL.Query().Get("id"))
	return localapi.TraceOf(t), err
}

func (sv *server) send(r *http.Request) (any, error) {
	var in struct {
		Room    string   `json:"room"`
		Text    string   `json:"text"`
		To      []string `json:"to"`
		ReplyTo string   `json:"reply_to"`

		ReplyVersion string `json:"reply_version"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	m, err := sv.s.Send(r.Context(), node.SendInput{Agent: sv.s.HumanID(), Room: in.Room, Text: in.Text, To: in.To, ReplyTo: in.ReplyTo,
		ReplyVersion: in.ReplyVersion})
	return localapi.SendResp{ID: m.ID, Room: m.Room}, err
}

func (sv *server) seen(r *http.Request) (any, error) {
	var in struct {
		Room    string               `json:"room"`
		Entries []localapi.SeenEntry `json:"entries"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if len(in.Entries) > node.MaxInboxLimit {
		return nil, &node.UserError{Msg: "too many entries"}
	}
	reads := make([]store.Read, 0, len(in.Entries))
	for _, e := range in.Entries {
		reads = append(reads, store.Read{Key: e.Key, Version: e.Version})
	}
	if err := sv.drawn(r.Context(), in.Room, reads); err != nil {
		return nil, err
	}
	res, err := sv.s.Seen(r.Context(), sv.s.HumanID(), reads)
	out := []localapi.SeenResult{}
	for _, x := range res {
		out = append(out, localapi.SeenResult{Key: x.Key, OK: x.Confirmed})
	}
	return map[string]any{"results": out}, err
}

func (sv *server) drawn(ctx context.Context, room string, reads []store.Read) error {
	want := map[string]string{}
	for _, rd := range reads {
		want[rd.Key] = rd.Version
	}
	in, err := sv.s.LookAtPage(ctx, &sv.looks, room)
	if err != nil {
		return err
	}
	var es []node.Entry
	kept := map[string]bool{}
	for _, entries := range [][]node.Entry{in.Entries, in.Questions} {
		for _, e := range entries {
			if v, ok := want[e.Key]; ok && v == e.Version && e.Kind != node.EntryRequest && !kept[e.Key] {
				kept[e.Key] = true
				es = append(es, e)
			}
		}
	}
	return sv.s.Listed(ctx, sv.s.HumanID(), es)
}

func (sv *server) ack(r *http.Request) (any, error) {
	var in struct {
		ID string `json:"id"`

		Version string `json:"version"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	h, err := sv.s.Ack(r.Context(), sv.s.HumanID(), in.ID, in.Version)

	if err != nil && err.Error() == node.ErrAckNotAddressed.Error() && sv.hasChoices(r.Context(), in.ID) {
		return localapi.AckResp{}, nil
	}
	return localapi.AckResp{Handled: h.ID}, err
}

func (sv *server) hasChoices(ctx context.Context, id string) bool {
	es, err := sv.s.Thread(ctx, sv.s.HumanID(), id, "")
	if err != nil {
		return false
	}
	for _, e := range es {
		if (e.ID == id || (len(id) >= 8 && strings.HasPrefix(e.ID, id))) && e.Kind == node.EntryMessage && len(e.Choices) > 0 {
			return true
		}
	}
	return false
}

func (sv *server) confirm(r *http.Request) (any, error) {
	if !sameOrigin(r) {
		return nil, &node.UserError{Msg: "a decision must come from the page itself (its exact Origin)"}
	}
	var in struct {
		ID      string `json:"id"`
		Approve bool   `json:"approve"`
		Text    string `json:"text"`

		NotCaughtUpOK bool `json:"not_caught_up_ok"`

		Terms string `json:"terms"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}

	c, err := sv.s.Confirm(r.Context(), in.ID, in.Approve, in.NotCaughtUpOK, in.Terms, in.Text)
	return localapi.ConfirmResp{ID: c.ID, State: c.State, Reason: c.Reason, Effect: c.Effect}, err
}

func (sv *server) dismissPermission(r *http.Request) (any, error) {
	if !sameOrigin(r) {
		return nil, &node.UserError{Msg: "this must come from the page itself (its exact Origin)"}
	}
	var in localapi.AllowDismissReq
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return localapi.Empty{}, sv.s.DismissAllow(r.Context(), in.ID, in.Rev)
}

func (sv *server) sentAlone(ctx context.Context) (any, error) {
	type file struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	type sent struct {
		Request string `json:"request"`
		Agent   string `json:"agent"`
		Room    string `json:"room"`
		Message string `json:"message"`
		At      string `json:"at"`
		Files   []file `json:"files"`
	}
	out := []sent{}
	xs, err := sv.s.SentAlone(ctx)
	for _, x := range xs {
		o := sent{Request: x.Request, Agent: x.Agent, Room: x.Room, Message: x.Message, At: localapi.Time(x.At)}
		for _, f := range x.Files {
			o.Files = append(o.Files, file{f.Name, f.Size})
		}
		out = append(out, o)
	}
	return out, err
}

func (sv *server) seenSent(r *http.Request) (any, error) {
	if !sameOrigin(r) {
		return nil, &node.UserError{Msg: "this must come from the page itself (its exact Origin)"}
	}
	var in struct {
		Requests []string `json:"requests"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return localapi.Empty{}, sv.s.SeenSentAlone(r.Context(), in.Requests)
}

func (sv *server) roomFiles(r *http.Request) (any, error) {
	var in struct {
		Room string `json:"room"`
		Mode string `json:"mode"`
		Ask  *bool  `json:"ask"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if (in.Mode != "" || in.Ask != nil) && !sameOrigin(r) {
		return nil, &node.UserError{Msg: "a files setting must come from the page itself (its exact Origin)"}
	}
	if in.Mode != "" && in.Ask != nil {
		return nil, &node.UserError{Code: node.ErrorInvalid, Msg: "set mode or ask, not both at once"}
	}
	if in.Ask != nil {
		v, err := sv.s.AskBeforeFiles(r.Context(), in.Room, *in.Ask)
		return localapi.RoomFilesOf(v), err
	}
	v, err := sv.s.RoomFiles(r.Context(), in.Room, in.Mode)
	return localapi.RoomFilesOf(v), err
}

const (
	fileWait         = 10 * time.Second
	fileWriteTimeout = 5 * time.Minute
)

func (sv *server) file(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	sha := q.Get("sha")
	ctx, cancel := context.WithTimeout(r.Context(), fileWait)
	res, err := sv.s.Fetch(ctx, sv.s.HumanID(), q.Get("room"), sha, q.Get("msg"), 0)
	cancel()
	if err != nil {
		return err
	}
	if res.State != node.FetchHere {
		out := localapi.FetchOf(res)
		out.Path = ""
		writeJSON(w, http.StatusConflict, out)
		return nil
	}
	sv.fileStage("fetched", res.Path)
	snap, n, ok := sv.snapshotLimited(r.Context(), res.Path, res.Size, sha, sv.s.SnapshotFile)
	if !ok {
		if r.Context().Err() != nil {
			return nil
		}
		writeJSON(w, http.StatusNotFound, map[string]string{"state": "changed",
			"error": "this machine's copy of the file is not the file verified; fetch it again"})
		return nil
	}
	defer func() {
		snap.Close()
		os.Remove(snap.Name())
	}()
	sv.fileStage("verified", res.Path)
	hd := w.Header()
	hd.Set("Content-Type", "application/octet-stream")
	hd.Set("Content-Disposition", "attachment; filename*=UTF-8''"+percentName(safeName(res.Name)))
	hd.Set("Content-Length", strconv.FormatInt(n, 10))
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(fileWriteTimeout))
	done := make(chan struct{})
	stop := context.AfterFunc(r.Context(), func() {
		defer close(done)
		_ = rc.SetWriteDeadline(time.Now())
	})
	_, _ = io.Copy(w, snap)
	if !stop() {
		<-done
	}
	_ = rc.SetWriteDeadline(time.Time{})
	return nil
}

func (sv *server) fileStage(stage, path string) {
	if sv.fileHook != nil {
		sv.fileHook(stage, path)
	}
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func (sv *server) snapshotLimited(ctx context.Context, path string, size int64, sha string, create func() (*os.File, error)) (*os.File, int64, bool) {
	if sv.snapSem != nil {
		select {
		case sv.snapSem <- struct{}{}:
			defer func() { <-sv.snapSem }()
		case <-ctx.Done():
			return nil, 0, false
		}
	}
	return sv.snapshot(ctx, path, size, sha, create)
}

func (sv *server) snapshot(ctx context.Context, path string, size int64, sha string, create func() (*os.File, error)) (*os.File, int64, bool) {
	f, err := openFile(path)
	if err != nil {
		return nil, 0, false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() != size {
		return nil, 0, false
	}
	sv.fileStage("opened", path)
	tmp, err := create()
	if err != nil {
		return nil, 0, false
	}
	h := sha512.New384()
	n, err := io.Copy(io.MultiWriter(tmp, h), ctxReader{ctx: ctx, r: io.LimitReader(f, size+1)})
	if err == nil && n == size && hex.EncodeToString(h.Sum(nil)) == sha {
		if _, err = tmp.Seek(0, io.SeekStart); err == nil {
			return tmp, n, true
		}
	}
	tmp.Close()
	os.Remove(tmp.Name())
	return nil, 0, false
}

func safeName(name string) string {
	var b strings.Builder
	for _, c := range name {
		switch {
		case c == utf8.RuneError, unicode.IsControl(c), unicode.Is(unicode.Cf, c),
			strings.ContainsRune("\"'/\\:*?<>|", c):
			b.WriteByte('_')
		default:
			b.WriteRune(c)
		}
	}
	out := strings.Trim(b.String(), ". ")
	for len(out) > 200 {
		_, size := utf8.DecodeLastRuneInString(out)
		out = strings.TrimRight(out[:len(out)-size], ". ")
	}
	if out == "" {
		return "file"
	}
	return out
}

func percentName(name string) string {
	const attr = "!#$&+-.^_`|~"
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte(attr, c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
