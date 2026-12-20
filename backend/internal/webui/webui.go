// Package webui serves the built dashboard (frontend/dist) next to the API so
// a single process can run the whole app (used by the launchd agent).
package webui

import (
	"fmt"
	iofs "io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Handler returns a handler that sends /api/ requests to api and serves
// static files from dir for everything else. Unknown paths fall back to
// index.html (the dashboard uses hash routes, so this is only a safety net).
// dir must contain index.html.
func Handler(dir string, api http.Handler) (http.Handler, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("FRONTEND_DIR: %w", err)
	}
	if fi, err := os.Stat(filepath.Join(abs, "index.html")); err != nil || fi.IsDir() {
		return nil, fmt.Errorf("FRONTEND_DIR %q has no index.html (run `make build` first)", abs)
	}
	root := os.DirFS(abs)
	files := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			api.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		setHeaders(w.Header(), r.URL.Path)
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" {
			if fi, err := iofs.Stat(root, name); err != nil || fi.IsDir() {
				// SPA fallback: serve the shell for unknown paths.
				r = r.Clone(r.Context())
				r.URL.Path = "/"
				setHeaders(w.Header(), "/")
			}
		}
		files.ServeHTTP(w, r)
	}), nil
}

// setHeaders applies security and caching headers. Hashed build assets are
// immutable; the HTML shell, manifest and service worker must be revalidated
// so updates reach the browser.
func setHeaders(h http.Header, p string) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	if strings.HasPrefix(p, "/assets/") {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
}
