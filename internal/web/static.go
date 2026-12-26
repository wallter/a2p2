package web

import (
	"embed"
	"net/http"
	"path"
)

//go:embed static
var assets embed.FS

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
