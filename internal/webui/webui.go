// Package webui serves the overview page built from the web directory.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

// dist is filled by the frontend build. It only holds a placeholder otherwise.
//
//go:embed all:dist
var embedded embed.FS

// Assets returns the built frontend.
func Assets() (fs.FS, error) {
	return fs.Sub(embedded, "dist")
}

// Handler serves the files with restrictive security headers.
func Handler(assets fs.FS) http.Handler {
	files := http.FileServerFS(assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "no-referrer")

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			if _, err := fs.Stat(assets, "index.html"); err != nil {
				http.Error(w, "the frontend is not part of this build; run make build", http.StatusNotFound)
				return
			}
		} else if info, err := fs.Stat(assets, name); err != nil || info.IsDir() || strings.HasPrefix(name, ".") {
			// Directory listings and placeholders are not served.
			http.NotFound(w, r)
			return
		}
		// Files below assets/ carry a content hash in their name.
		if strings.HasPrefix(name, "assets/") {
			header.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			header.Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}
