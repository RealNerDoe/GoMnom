// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/config"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func testDB(t *testing.T, migrate bool) *storage.DB {
	t.Helper()
	db, err := storage.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if migrate {
		if _, err := db.Migrate(context.Background(), storage.MigrateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

type fakeObserver struct {
	mu     sync.Mutex
	routes []string
}

func (f *fakeObserver) ObserveRequest(method, route string, status int, _ time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes = append(f.routes, route)
}

var uiFS = fstest.MapFS{
	"index.html":           {Data: []byte("<html>shell</html>")},
	"manifest.webmanifest": {Data: []byte(`{}`)},
	"sw.js":                {Data: []byte("sw")},
}

func newTestHandler(t *testing.T, ui bool, obs Observer) http.Handler {
	t.Helper()
	db := testDB(t, true)
	return NewHandler(Deps{
		Config:      config.Config{UIEnabled: ui},
		DB:          db,
		Idempotency: storage.NewIdempotencyStore(db, nil),
		Observer:    obs,
		UI:          uiFS,
	})
}

func do(h http.Handler, method, target string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func decodeProblem(t *testing.T, rr *httptest.ResponseRecorder) Problem {
	t.Helper()
	if ct := rr.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("Content-Type = %q, body %s", ct, rr.Body)
	}
	var p Problem
	if err := json.Unmarshal(rr.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestHealthAndReadiness(t *testing.T) {
	h := newTestHandler(t, true, nil)
	if rr := do(h, "GET", "/healthz", nil); rr.Code != 200 || rr.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("healthz: %d %v", rr.Code, rr.Header())
	}
	rr := do(h, "GET", "/readyz", nil)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), fmt.Sprintf(`"schemaVersion":%d`, storage.LatestVersion())) {
		t.Fatalf("readyz: %d %s", rr.Code, rr.Body)
	}

	unmigrated := NewHandler(Deps{DB: testDB(t, false)})
	if rr := do(unmigrated, "GET", "/readyz", nil); rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz on unmigrated db: %d", rr.Code)
	}
}

func TestSystemInfoAndHeaders(t *testing.T) {
	obs := &fakeObserver{}
	for _, ui := range []bool{true, false} {
		h := newTestHandler(t, ui, obs)
		rr := do(h, "GET", "/api/v1/system/info", nil)
		if rr.Code != 200 {
			t.Fatalf("status %d: %s", rr.Code, rr.Body)
		}
		var info SystemInfo
		if err := json.Unmarshal(rr.Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		if info.UiEnabled != ui || info.SchemaVersion != storage.LatestVersion() || info.ApiVersion != apiContractVersion || info.Version == "" {
			t.Fatalf("info = %+v", info)
		}
		hdr := rr.Header()
		if hdr.Get("X-Request-ID") == "" || hdr.Get("Cache-Control") != "no-store" ||
			hdr.Get("Content-Security-Policy") != apiCSP || hdr.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("headers = %v", hdr)
		}
	}
	if len(obs.routes) == 0 || obs.routes[0] != "GET /api/v1/system/info" {
		t.Fatalf("observed routes = %v", obs.routes)
	}
}

func TestOpenAPISpecIsServed(t *testing.T) {
	rr := do(newTestHandler(t, false, nil), "GET", "/api/v1/openapi.yaml", nil)
	if rr.Code != 200 || rr.Header().Get("Content-Type") != "application/yaml" || !strings.Contains(rr.Body.String(), "openapi: 3.1.0") {
		t.Fatalf("spec: %d %v", rr.Code, rr.Header())
	}
}

func TestAPIErrorsAreProblems(t *testing.T) {
	h := newTestHandler(t, true, nil)

	rr := do(h, "GET", "/api/v1/does-not-exist", nil)
	if rr.Code != 404 {
		t.Fatalf("unknown API path: %d", rr.Code)
	}
	p := decodeProblem(t, rr)
	if p.Type != ProblemTypePrefix+ProblemNotFound || p.RequestId == nil || *p.RequestId != rr.Header().Get("X-Request-ID") {
		t.Fatalf("problem = %+v", p)
	}

	rr = do(h, "POST", "/api/v1/system/info", nil)
	if rr.Code != 405 || !strings.Contains(rr.Header().Get("Allow"), "GET") {
		t.Fatalf("POST system/info: %d allow=%q", rr.Code, rr.Header().Get("Allow"))
	}
	decodeProblem(t, rr)

	// The SPA fallback must never answer API paths.
	if rr := do(h, "GET", "/api/v2/anything", nil); rr.Code != 404 || strings.Contains(rr.Body.String(), "shell") {
		t.Fatalf("API path served UI: %d %s", rr.Code, rr.Body)
	}
}

func TestUIToggle(t *testing.T) {
	on := newTestHandler(t, true, nil)
	for _, p := range []string{"/", "/plan/2026-12-07", "/manifest.webmanifest", "/sw.js"} {
		rr := do(on, "GET", p, nil)
		if rr.Code != 200 {
			t.Errorf("UI on %s: %d", p, rr.Code)
		}
		if rr.Header().Get("Content-Security-Policy") != uiCSP {
			t.Errorf("UI on %s: CSP %q", p, rr.Header().Get("Content-Security-Policy"))
		}
	}

	off := newTestHandler(t, false, nil)
	for _, p := range []string{"/", "/index.html", "/plan/2026-12-07", "/manifest.webmanifest", "/sw.js", "/assets/x.js"} {
		if rr := do(off, "GET", p, nil); rr.Code != 404 || strings.Contains(rr.Body.String(), "shell") {
			t.Errorf("UI off %s: %d %s", p, rr.Code, rr.Body)
		}
	}
	if rr := do(off, "GET", "/api/v1/system/info", nil); rr.Code != 200 {
		t.Errorf("API must work headless: %d", rr.Code)
	}
}

func TestRequestIDPropagation(t *testing.T) {
	h := newTestHandler(t, false, nil)
	if got := do(h, "GET", "/healthz", map[string]string{"X-Request-ID": "abc-123"}).Header().Get("X-Request-ID"); got != "abc-123" {
		t.Errorf("valid id not kept: %q", got)
	}
	if got := do(h, "GET", "/healthz", map[string]string{"X-Request-ID": "bad id\nwith newline"}).Header().Get("X-Request-ID"); got == "" || strings.ContainsAny(got, " \n") {
		t.Errorf("invalid id not replaced: %q", got)
	}
}

func TestPanicBecomesProblem(t *testing.T) {
	h := withRequestID(withRecover(discardLogger())(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})))
	rr := do(h, "GET", "/api/v1/x", nil)
	if rr.Code != 500 {
		t.Fatalf("status %d", rr.Code)
	}
	if p := decodeProblem(t, rr); p.Type != ProblemTypePrefix+ProblemInternal {
		t.Fatalf("problem %+v", p)
	}
}

func TestClientIPAndHTTPS(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16")}
	cases := []struct {
		name, remote, xff, proto, want string
		secure                         bool
	}{
		{"direct client ignores headers", "203.0.113.7:5000", "1.2.3.4", "https", "203.0.113.7", false},
		{"trusted proxy forwards client", "172.18.0.5:5000", "198.51.100.9", "https", "198.51.100.9", true},
		{"spoofed left entries are ignored", "172.18.0.5:5000", "6.6.6.6, 198.51.100.9", "http", "198.51.100.9", false},
		{"chain of trusted proxies", "172.18.0.5:5000", "198.51.100.9, 172.18.0.9", "", "198.51.100.9", false},
		{"garbage stops the chain", "172.18.0.5:5000", "198.51.100.9, nonsense", "", "172.18.0.5", false},
		{"no header from proxy", "172.18.0.5:5000", "", "", "172.18.0.5", false},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if c.proto != "" {
			r.Header.Set("X-Forwarded-Proto", c.proto)
		}
		ip, secure := clientIP(r, trusted)
		if ip.String() != c.want || secure != c.secure {
			t.Errorf("%s: got %s secure=%v, want %s secure=%v", c.name, ip, secure, c.want, c.secure)
		}
	}
}

func TestHSTSOnlyWhenSecure(t *testing.T) {
	db := testDB(t, true)
	h := NewHandler(Deps{DB: db, Config: config.Config{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("198.18.0.0/15")}}})
	req := httptest.NewRequest("GET", "/healthz", nil)
	req.RemoteAddr = "198.18.0.1:1234" // httptest's default peer 192.0.2.1 stays untrusted
	req.Header.Set("X-Forwarded-Proto", "https")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Header().Get("Strict-Transport-Security") == "" {
		t.Error("HSTS missing behind trusted HTTPS proxy")
	}
	if do(h, "GET", "/healthz", map[string]string{"X-Forwarded-Proto": "https"}).Header().Get("Strict-Transport-Security") != "" {
		t.Error("HSTS must not be set for untrusted forwarded proto")
	}
}

// Audit finding R2: anonymous requests leave no idempotency records.
func TestAnonymousRequestsAreNotStoredForIdempotency(t *testing.T) {
	e := newEnv(t)
	for i := range 3 {
		e.client().do("POST", "/api/v1/auth/password-login", map[string]string{"email": "nobody@example.org", "password": "wrong password!"},
			map[string]string{"Idempotency-Key": fmt.Sprintf("k%d", i)})
	}
	var n int
	if err := e.db.R.QueryRow(`SELECT count(*) FROM idempotency_keys`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("stored records: %d %v", n, err)
	}
}
