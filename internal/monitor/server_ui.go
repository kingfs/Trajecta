// server_ui.go holds the embedded Monitor UI handler and static asset serving.

package monitor

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed ui/dist/*
var uiFS embed.FS

func appHandler() http.Handler {
	distFS, err := fs.Sub(uiFS, "ui/dist")
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "embedded ui not available", http.StatusInternalServerError)
		})
	}

	fileServer := http.FileServer(http.FS(distFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}

		clean := strings.TrimPrefix(pathClean(r.URL.EscapedPath()), "/")
		if clean == "" {
			serveEmbeddedIndex(distFS, w, r)
			return
		}
		if _, err := fs.Stat(distFS, clean); err == nil {
			if strings.HasPrefix(clean, "assets/") {
				// Content-hashed build output: a new build changes the name,
				// so the bytes under one name never change.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// A missing build asset must 404, not fall back to index.html: a
		// browser holding a cached pre-rebuild index asks for the old hashed
		// names, and answering a module-script request with HTML makes the
		// browser reject it on MIME type and white-screen the console.
		if strings.HasPrefix(clean, "assets/") {
			http.NotFound(w, r)
			return
		}
		serveEmbeddedIndex(distFS, w, r)
	})
}

func serveEmbeddedIndex(distFS fs.FS, w http.ResponseWriter, r *http.Request) {
	content, err := fs.ReadFile(distFS, "index.html")
	if err != nil {
		http.Error(w, "embedded ui not available", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// The entry point names the current hashed assets; a cached copy from a
	// previous build would request names this binary no longer carries.
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(content)
}
