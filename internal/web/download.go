package web

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wallter/a2p2/internal/localapi"
	"github.com/wallter/a2p2/internal/node"
)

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
		WriteJSON(w, http.StatusConflict, out)
		return nil
	}
	sv.fileStage("fetched", res.Path)
	snap, n, ok := sv.snapshotLimited(r.Context(), res.Path, res.Size, sha, sv.s.SnapshotFile)
	if !ok {
		if r.Context().Err() != nil {
			return nil
		}
		WriteJSON(w, http.StatusNotFound, map[string]string{"state": "changed",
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
