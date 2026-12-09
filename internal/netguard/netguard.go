// SPDX-License-Identifier: MPL-2.0

// Package netguard fetches user-supplied URLs without letting them reach
// the server's own network (SSRF). Every connection is checked after DNS
// resolution, at dial time, so redirects and DNS rebinding cannot sneak a
// private address past the check. Responses are size- and time-limited.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Errors. ErrBlocked is returned for addresses that are not public.
var (
	ErrBlocked     = errors.New("address is not allowed")
	ErrScheme      = errors.New("only http and https URLs are allowed")
	ErrPort        = errors.New("only ports 80 and 443 are allowed")
	ErrTooLarge    = errors.New("response is too large")
	ErrContentType = errors.New("unexpected content type")
	ErrStatus      = errors.New("unexpected HTTP status")
	ErrRedirects   = errors.New("too many redirects")
)

// Options configure a Fetcher. Zero values take the defaults.
type Options struct {
	MaxBytes     int64         // default 2 MiB
	Timeout      time.Duration // whole request incl. redirects, default 10 s
	MaxRedirects int           // default 5
	// Allowed are networks reachable although not public, e.g. a recipe
	// server in the LAN. Empty by default.
	Allowed []netip.Prefix
	// UserAgent sent with requests.
	UserAgent string
	// AllowAnyPort lifts the port 80/443 rule. Only for tests with local
	// servers on random ports; never set it from configuration.
	AllowAnyPort bool
}

// Fetcher performs guarded GET requests.
type Fetcher struct {
	client *http.Client
	opts   Options
}

// blocked lists ranges that are never public (beyond what netip's
// predicates cover).
var blocked = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this network"
	netip.MustParsePrefix("100.64.0.0/10"),   // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // documentation
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // documentation
	netip.MustParsePrefix("203.0.113.0/24"),  // documentation
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved, incl. broadcast
	netip.MustParsePrefix("64:ff9b::/96"),    // NAT64 can map to private IPv4
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001:db8::/32"),  // documentation
	netip.MustParsePrefix("2002::/16"),      // 6to4 embeds IPv4
	netip.MustParsePrefix("2001::/32"),      // Teredo embeds IPv4
	netip.MustParsePrefix("192.88.99.0/24"), // former 6to4 relay anycast
	netip.MustParsePrefix("::/96"),          // IPv4-compatible (deprecated)
	netip.MustParsePrefix("100::/64"),       // discard-only
	netip.MustParsePrefix("2001:10::/28"),   // ORCHID (deprecated)
	netip.MustParsePrefix("2001:20::/28"),   // ORCHIDv2
	netip.MustParsePrefix("fec0::/10"),      // site-local (deprecated)
}

// Public reports whether ip is a public unicast address.
func Public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || !ip.IsGlobalUnicast() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// New creates a Fetcher.
func New(opts Options) *Fetcher {
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = 2 << 20
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}
	if opts.MaxRedirects <= 0 {
		opts.MaxRedirects = 5
	}
	if opts.UserAgent == "" {
		opts.UserAgent = "GoMnom recipe import"
	}
	f := &Fetcher{opts: opts}
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: f.control}
	transport := &http.Transport{
		Proxy:                 nil, // a proxy would hide the real destination
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: opts.Timeout,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
		DisableCompression:    false,
	}
	f.client = &http.Client{
		Transport: transport,
		Timeout:   opts.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > opts.MaxRedirects {
				return ErrRedirects
			}
			return f.checkURL(req.URL)
		},
	}
	return f
}

// control runs for every connection after DNS resolution.
func (f *Fetcher) control(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrBlocked, address)
	}
	if !f.allowedIP(ap.Addr()) {
		return fmt.Errorf("%w: %s", ErrBlocked, ap.Addr())
	}
	return nil
}

func (f *Fetcher) allowedIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if Public(ip) {
		return true
	}
	return slices.ContainsFunc(f.opts.Allowed, func(p netip.Prefix) bool { return p.Contains(ip) })
}

func (f *Fetcher) checkURL(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return ErrScheme
	}
	if u.User != nil {
		return fmt.Errorf("%w: credentials in URLs are not allowed", ErrBlocked)
	}
	if port := u.Port(); port != "" && !f.opts.AllowAnyPort && port != "80" && port != "443" {
		return ErrPort
	}
	if u.Hostname() == "" {
		return fmt.Errorf("%w: no host", ErrBlocked)
	}
	// Literal addresses are rejected early for a clear error; host names
	// are checked at dial time.
	if ip, err := netip.ParseAddr(strings.Trim(u.Hostname(), "[]")); err == nil && !f.allowedIP(ip) {
		return fmt.Errorf("%w: %s", ErrBlocked, ip)
	}
	return nil
}

// Do sends a request built elsewhere (e.g. Web Push) through the guard:
// the URL rules apply up front, the address rules at dial time.
func (f *Fetcher) Do(req *http.Request) (*http.Response, error) {
	if err := f.checkURL(req.URL); err != nil {
		return nil, err
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", f.opts.UserAgent)
	}
	return f.client.Do(req)
}

// Response is a fetched document.
type Response struct {
	FinalURL    *url.URL
	ContentType string
	Body        []byte
}

// Get fetches rawURL if its content type is one of accept (media types
// without parameters, e.g. "text/html").
func (f *Fetcher) Get(ctx context.Context, rawURL string, accept ...string) (Response, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return Response{}, fmt.Errorf("%w: %w", ErrScheme, err)
	}
	if err := f.checkURL(u); err != nil {
		return Response{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Response{}, err
	}
	req.Header.Set("User-Agent", f.opts.UserAgent)
	req.Header.Set("Accept", strings.Join(accept, ", ")+", */*;q=0.1")
	res, err := f.client.Do(req)
	if err != nil {
		return Response{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Response{}, fmt.Errorf("%w %d", ErrStatus, res.StatusCode)
	}
	mt, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if len(accept) > 0 && !slices.Contains(accept, mt) {
		return Response{}, fmt.Errorf("%w %q", ErrContentType, mt)
	}
	if res.ContentLength > f.opts.MaxBytes {
		return Response{}, ErrTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, f.opts.MaxBytes+1))
	if err != nil {
		return Response{}, err
	}
	if int64(len(body)) > f.opts.MaxBytes {
		return Response{}, ErrTooLarge
	}
	return Response{FinalURL: res.Request.URL, ContentType: mt, Body: body}, nil
}
