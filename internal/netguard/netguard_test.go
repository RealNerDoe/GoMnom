// SPDX-License-Identifier: MPL-2.0

package netguard

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.215.14": true, "2a00:1450:4001:80b::200e": true,
		"127.0.0.1": false, "10.1.2.3": false, "172.16.0.1": false, "192.168.1.10": false, "169.254.169.254": false,
		"100.64.0.1": false, "0.0.0.0": false, "255.255.255.255": false, "224.0.0.1": false, "198.18.0.1": false,
		"::1": false, "fe80::1": false, "fc00::1": false, "::ffff:127.0.0.1": false, "::ffff:10.0.0.1": false,
		"64:ff9b::a00:1": false, "2002:a00:1::": false, "::": false,
		// Audit finding R3: special-purpose ranges that netip calls global.
		"::7f00:1": false, "fec0::1": false, "100::1": false, "2001:10::1": false, "2001:20::1": false, "192.88.99.1": false,
	} {
		if got := Public(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Public(%s) = %v", addr, got)
		}
	}
}

func testFetcher(allowed ...string) *Fetcher {
	opts := Options{MaxBytes: 1024, AllowAnyPort: true}
	for _, a := range allowed {
		opts.Allowed = append(opts.Allowed, netip.MustParsePrefix(a))
	}
	return New(opts)
}

func TestGuards(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/recipe":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html>ok</html>"))
		case "/big":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(strings.Repeat("x", 4096)))
		case "/image":
			w.Header().Set("Content-Type", "image/png")
		case "/to-metadata":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		case "/to-ftp":
			http.Redirect(w, r, "ftp://example.org/", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	// Loopback is blocked by default, also behind a host name (dial-time check).
	if _, err := testFetcher().Get(ctx, srv.URL+"/recipe", "text/html"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("loopback literal: %v", err)
	}
	byName := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	if _, err := testFetcher().Get(ctx, byName+"/recipe", "text/html"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("loopback by name: %v", err)
	}

	f := testFetcher("127.0.0.0/8")
	res, err := f.Get(ctx, srv.URL+"/recipe", "text/html")
	if err != nil || string(res.Body) != "<html>ok</html>" || res.ContentType != "text/html" {
		t.Fatalf("allowed fetch: %v %q", err, res.Body)
	}
	for path, want := range map[string]error{
		"/big": ErrTooLarge, "/image": ErrContentType, "/to-metadata": ErrBlocked, "/to-ftp": ErrScheme,
		"/loop": ErrRedirects, "/missing": ErrStatus,
	} {
		if _, err := f.Get(ctx, srv.URL+path, "text/html"); !errors.Is(err, want) {
			t.Errorf("%s: got %v, want %v", path, err, want)
		}
	}
	for raw, want := range map[string]error{
		"file:///etc/passwd": ErrScheme, "gopher://x": ErrScheme, "http://user:pw@example.org/": ErrBlocked,
		"http://[::1]/": ErrBlocked, "http://10.0.0.1/": ErrBlocked,
	} {
		if _, err := f.Get(ctx, raw, "text/html"); !errors.Is(err, want) {
			t.Errorf("%s: got %v, want %v", raw, err, want)
		}
	}
	if _, err := New(Options{}).Get(ctx, "http://example.org:8080/", "text/html"); !errors.Is(err, ErrPort) {
		t.Errorf("non-standard port: %v", err)
	}
}

// Push endpoints come from browsers: Do must refuse private targets.
func TestDoRefusesPrivateTargets(t *testing.T) {
	f := New(Options{})
	for _, u := range []string{"https://127.0.0.1/push", "https://[::1]/push", "https://169.254.169.254/latest", "https://10.0.0.5/x", "ftp://example.org/"} {
		req, _ := http.NewRequest(http.MethodPost, u, nil)
		if _, err := f.Do(req); err == nil {
			t.Errorf("%s allowed", u)
		}
	}
}
