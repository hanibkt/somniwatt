// Package webui serves the dashboard that is built into the server. The build
// copies the static export (web/out) into dist; in the repository dist holds
// only a placeholder.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var dist embed.FS

// Handler serves the embedded dashboard.
func Handler() http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // the path is fixed and valid
	}
	return serve(sub)
}

func serve(files fs.FS) http.Handler {
	fileServer := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "."
		}
		info, err := fs.Stat(files, name)
		if err == nil && info.IsDir() {
			// No directory listings.
			_, err = fs.Stat(files, path.Join(name, "index.html"))
		}
		// Dot files are build housekeeping, not part of the dashboard.
		if err != nil || (name != "." && strings.HasPrefix(path.Base(name), ".")) {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		// Next.js puts a content hash in these names.
		if strings.HasPrefix(name, "_next/static/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		fileServer.ServeHTTP(w, r)
	})
}
