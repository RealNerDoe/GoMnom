// SPDX-License-Identifier: MPL-2.0

package webui

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":             {Data: []byte("<html>shell</html>")},
		"sw.js":                  {Data: []byte("self.x=1")},
		"manifest.webmanifest":   {Data: []byte(`{"name":"GoMnom"}`)},
		"assets/index-abc123.js": {Data: []byte("console.log(1)")},
		"icons/icon-192.png":     {Data: []byte("png")},
	}
}

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(method, target, nil))
	return rr
}

func TestHandlerCachingAndFallback(t *testing.T) {
	h := Handler(testFS())
	cases := []struct {
		path, cache, ctype, body string
		status                   int
	}{
		{"/", "no-cache", "text/html", "shell", 200},
		{"/plan/2026-12-07", "no-cache", "text/html", "shell", 200},
		{"/assets/index-abc123.js", "public, max-age=31536000, immutable", "javascript", "console", 200},
		{"/sw.js", "no-cache", "javascript", "self", 200},
		{"/manifest.webmanifest", "no-cache", "application/manifest+json", "GoMnom", 200},
		{"/icons/icon-192.png", "public, max-age=86400", "image/png", "png", 200},
		{"/assets/missing.js", "no-store", "text/plain", "not found", 404},
		{"/../../etc/passwd", "no-store", "text/plain", "invalid path", 400},
		{"/assets/..%2f..%2findex.html", "no-store", "text/plain", "invalid path", 400},
	}
	for _, c := range cases {
		rr := get(t, h, http.MethodGet, c.path)
		if rr.Code != c.status {
			t.Errorf("%s: status %d, want %d", c.path, rr.Code, c.status)
		}
		if got := rr.Header().Get("Cache-Control"); got != c.cache {
			t.Errorf("%s: Cache-Control %q, want %q", c.path, got, c.cache)
		}
		if got := rr.Header().Get("Content-Type"); !strings.Contains(got, c.ctype) {
			t.Errorf("%s: Content-Type %q, want %q", c.path, got, c.ctype)
		}
		if !strings.Contains(rr.Body.String(), c.body) {
			t.Errorf("%s: body %q", c.path, rr.Body.String())
		}
	}
}

func TestHandlerRejectsWrites(t *testing.T) {
	rr := get(t, Handler(testFS()), http.MethodPost, "/")
	if rr.Code != http.StatusMethodNotAllowed || rr.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST: %d %v", rr.Code, rr.Header())
	}
}

func TestEmbeddedPlaceholderExists(t *testing.T) {
	if _, err := fs.Stat(Dist(), "index.html"); err != nil {
		t.Fatalf("embedded index.html missing: %v", err)
	}
}
