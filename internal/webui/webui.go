// Package webui serves the alfred-web dashboard (a SvelteKit single-page app) next to the API,
// so one container answers on one port and the browser sees one origin (T18).
package webui

import (
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

// Handler sends /api to api and serves the app build in dir: a file if it exists, otherwise
// index.html, so client-side routes like /settings work. dir "" serves the API only.
// The cache rules are the ones of alfred-web's nginx.conf.template.
func Handler(api http.Handler, dir string) http.Handler {
	if dir == "" {
		return api
	}
	fsys := os.DirFS(dir)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			api.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if fi, err := fs.Stat(fsys, name); err == nil && fi.Mode().IsRegular() && name != "index.html" {
			if strings.HasPrefix(name, "_app/immutable/") { // content hash in the name
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			serve(w, r, fsys, name)
			return
		}
		if path.Ext(name) != "" && name != "index.html" {
			http.NotFound(w, r) // a missing asset; the app as HTML would hide the error
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		serve(w, r, fsys, "index.html")
	})
}

func serve(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	f, err := fsys.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// os.DirFS files are *os.File, which can seek (ServeContent needs that for ranges).
	http.ServeContent(w, r, name, fi.ModTime(), f.(io.ReadSeeker))
}
