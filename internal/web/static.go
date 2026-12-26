package web

import (
	"bytes"
	"compress/gzip"
	"embed"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed static
var assets embed.FS

// Files serves the plain files of the page on mux and returns what serves the
// page itself.
func Files(mux *http.ServeMux) (index http.HandlerFunc) {
	files, _ := assets.ReadDir("static")
	for _, f := range files {
		if f.Name() != "index.html" {
			mux.HandleFunc("GET /"+f.Name(), Plain(assets, f.Name()))
		}
	}
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	return Page(assets, "index.html")
}

// Plain serves a file of static that is the same for everybody. A browser keeps
// it and asks each time whether it is still the same.
func Plain(from embed.FS, file string) http.HandlerFunc {
	send, tag := compressed(from, file)
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", tag)
		send(w, r)
	}
}

// Page serves a file at an address that also gives other things: no browser
// keeps it.
func Page(from embed.FS, file string) http.HandlerFunc {
	send, _ := compressed(from, file)
	return send
}

// compressed packs a file once. An answer of /api is never packed: it can hold
// what a stranger wrote beside what is secret, and its size would tell of both.
func compressed(from embed.FS, file string) (send http.HandlerFunc, tag string) {
	plain, _ := from.ReadFile("static/" + file)
	var b bytes.Buffer
	z, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	_, _ = z.Write(plain)
	_ = z.Close()
	packed := b.Bytes()
	kind := map[string]string{".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml"}[path.Ext(file)]
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", kind+"; charset=utf-8")
		w.Header().Set("Vary", "Accept-Encoding")
		out := plain
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			out = packed
		}
		http.ServeContent(w, r, file, time.Time{}, bytes.NewReader(out))
	}, `W/"` + HashOf(string(plain))[:32] + `"` // weak: the same for both forms
}
