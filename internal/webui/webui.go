// SPDX-License-Identifier: MPL-2.0

// Package webui serves the embedded PWA build.
//
// The directory dist/ holds a placeholder index.html in the repository; the
// container build replaces it with the Vite output of web/ before compiling.
package webui

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var embedded embed.FS

// Dist returns the embedded build output.
func Dist() fs.FS {
	sub, err := fs.Sub(embedded, "dist")
	if err != nil {
		panic(err) // the directory is embedded at compile time
	}
	return sub
}

func init() {
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

// noCacheFiles must always be revalidated so clients pick up new releases:
// the HTML shell, the service worker and its registration, and the manifest.
var noCacheFiles = map[string]bool{
	"index.html":           true,
	"sw.js":                true,
	"registerSW.js":        true,
	"manifest.webmanifest": true,
	"push-sw.js":           true, // imported by sw.js
}

// Handler serves files from fsys with an SPA fallback: unknown paths without
// a file extension return index.html so the client router can handle them.
func Handler(fsys fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if strings.Contains(r.URL.Path, "..") {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "invalid path", http.StatusBadRequest)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if !serveFile(w, r, fsys, name) {
			if path.Ext(name) != "" {
				w.Header().Set("Cache-Control", "no-store")
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			serveFile(w, r, fsys, "index.html")
		}
	})
}

func serveFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) bool {
	info, err := fs.Stat(fsys, name)
	if err != nil || info.IsDir() {
		return false
	}
	h := w.Header()
	switch {
	case strings.HasPrefix(name, "assets/"):
		// Vite puts content-hashed files here; they never change.
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	case noCacheFiles[name] || strings.HasPrefix(name, "workbox-"):
		h.Set("Cache-Control", "no-cache")
	default:
		h.Set("Cache-Control", "public, max-age=86400")
	}
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		h.Set("Content-Type", ct)
	}
	http.ServeFileFS(w, r, fsys, name)
	return true
}
