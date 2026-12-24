package peer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wallter/a2p2/internal/core"
	"github.com/wallter/a2p2/internal/wire"
)

const pathFileV3 = "/p/v3/file/"

type FileHandler interface {
	ServeGet(ctx context.Context, from string, q wire.FileGet) (*wire.FileServe, error)
	ServePut(ctx context.Context, from string, q wire.FilePut, body io.Reader) (int64, error)
}

var fileDeadline = core.FileResponseMax + 5*time.Second

func isFileRoute(p string) bool { return strings.HasPrefix(p, pathFileV3) }

func fileRoute(h FileHandler) http.Handler {
	lims := newLimiters()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from := requestNode(r)
		if !lims.of(strangerRequest(r)).allow(from) {
			pullRefuse(w, &wire.PullError{Status: http.StatusTooManyRequests, Code: wire.CodeRateLimited, RetryAfter: time.Second})
			return
		}
		room, msg, sha, ok := filePath(r.URL.Path)
		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Now().Add(fileDeadline))
		_ = rc.SetReadDeadline(time.Now().Add(fileDeadline))
		switch r.Method {
		case http.MethodGet:
			if !ok {
				pullRefuse(w, wire.ErrNotHeldFile)
				return
			}
			off, okRange := rangeStart(r.Header.Get("Range"))
			if !okRange {
				pullRefuse(w, &wire.PullError{Status: http.StatusRequestedRangeNotSatisfiable, Code: wire.CodeBadRange})
				return
			}
			serveGet(w, r, h, from, wire.FileGet{Room: room, Msg: msg, SHA384: sha, Offset: off})
		case http.MethodPut:
			if !ok {
				pullRefuse(w, wire.ErrNotHeldFile)
				return
			}
			n, m, total, okRange := contentRange(r.Header.Get("Content-Range"))
			if !okRange || r.ContentLength != m-n+1 {
				pullRefuse(w, wire.ErrNotHeldFile)
				return
			}
			body := newDeadlineBody(http.MaxBytesReader(w, r.Body, m-n+1), rc)
			have, err := h.ServePut(r.Context(), from, wire.FilePut{Room: room, Msg: msg, SHA384: sha, Offset: n, Length: m - n + 1, Total: total}, body)
			body.finish()
			if err != nil {
				refuseFile(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]int64{"have": have})
		default:

			w.Header().Set("Allow", "GET, PUT")
			pullRefuse(w, &wire.PullError{Status: http.StatusMethodNotAllowed, Code: wire.CodeBadRequest})
		}
	})
}

type deadlineBody struct {
	io.ReadCloser
	rc   *http.ResponseController
	mu   sync.Mutex
	done bool
}

func newDeadlineBody(r io.ReadCloser, rc *http.ResponseController) *deadlineBody {
	return &deadlineBody{ReadCloser: r, rc: rc}
}

func (b *deadlineBody) finish() {
	b.mu.Lock()
	b.done = true
	b.mu.Unlock()
}

func (b *deadlineBody) Close() error {
	b.mu.Lock()
	if !b.done {
		_ = b.rc.SetReadDeadline(time.Now())
	}
	b.mu.Unlock()
	return b.ReadCloser.Close()
}

func serveGet(w http.ResponseWriter, r *http.Request, h FileHandler, from string, q wire.FileGet) {
	fs, err := h.ServeGet(r.Context(), from, q)
	if err != nil {
		refuseFile(w, err)
		return
	}
	if fs.Status == http.StatusAccepted {
		w.Header().Set("Retry-After", strconv.Itoa(retrySeconds(fs.RetryAfter)))
		writeJSON(w, http.StatusAccepted, map[string]string{"state": fs.State})
		return
	}
	defer fs.Body.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(fs.Length, 10))
	if fs.Status == http.StatusPartialContent {
		w.Header().Set("Content-Range", "bytes "+core.FormatOffset(fs.Offset)+"-"+core.FormatOffset(fs.Offset+fs.Length-1)+"/"+
			core.FormatOffset(fs.Total))
	}
	w.WriteHeader(fs.Status)

	limits := fs.Limits
	if limits.Window <= 0 {
		limits = wire.TransferLimits()
	}
	rr := wire.LimitRate(fs.Body, limits)
	rc := http.NewResponseController(w)

	var mu sync.Mutex
	finished := false
	cut := func() {
		mu.Lock()
		defer mu.Unlock()
		if !finished {
			_ = rc.SetWriteDeadline(time.Now())
		}
	}
	defer func() { mu.Lock(); finished = true; mu.Unlock() }()
	stop := rr.Watch(cut)
	defer stop()
	if fs.Done != nil {
		ended := make(chan struct{})
		defer close(ended)
		go func() {
			select {
			case <-fs.Done:
				cut()
			case <-ended:
			}
		}()
	}
	_, _ = io.Copy(w, rr)
}

func refuseFile(w http.ResponseWriter, err error) {
	var pe *wire.PullError
	if errors.As(err, &pe) {
		pullRefuse(w, pe)
		return
	}
	pullRefuse(w, &wire.PullError{Status: http.StatusServiceUnavailable, Code: wire.CodeUnavailable, RetryAfter: time.Second})
}

func filePath(p string) (room, msg, sha string, ok bool) {
	rest, found := strings.CutPrefix(p, pathFileV3)
	if !found {
		return "", "", "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 3 || !core.ValidRoom(parts[0]) || len(parts[1]) != core.IDHexLen || !core.IsLowerHex(parts[1]) || !core.ValidSHA384(parts[2]) {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

func rangeStart(h string) (int64, bool) {
	if h == "" {
		return 0, true
	}
	s, ok := strings.CutPrefix(h, "bytes=")
	if !ok {
		return 0, false
	}
	s, ok = strings.CutSuffix(s, "-")
	if !ok {
		return 0, false
	}
	return core.ParseOffset(s)
}

func contentRange(h string) (n, m, total int64, ok bool) {
	s, found := strings.CutPrefix(h, "bytes ")
	if !found {
		return 0, 0, 0, false
	}
	rng, size, found := strings.Cut(s, "/")
	if !found {
		return 0, 0, 0, false
	}
	a, b, found := strings.Cut(rng, "-")
	if !found {
		return 0, 0, 0, false
	}
	var ok1, ok2, ok3 bool
	n, ok1 = core.ParseOffset(a)
	m, ok2 = core.ParseOffset(b)
	total, ok3 = core.ParseOffset(size)
	if !ok1 || !ok2 || !ok3 || n > m || m >= total || total > core.MaxFileSize {
		return 0, 0, 0, false
	}
	return n, m, total, true
}
