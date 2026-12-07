// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"runtime/debug"
	"strings"
	"time"
)

type ctxKey int

const (
	ctxRequestID ctxKey = iota
	ctxClientIP
	ctxSecure
	ctxRoute
)

// RequestID returns the request's correlation ID.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(ctxRequestID).(string)
	return id
}

// ClientIPFrom returns the client address determined by the clientInfo
// middleware (honoring trusted proxies).
func ClientIPFrom(ctx context.Context) netip.Addr {
	ip, _ := ctx.Value(ctxClientIP).(netip.Addr)
	return ip
}

// IsSecure reports whether the client connection used HTTPS (directly or via
// a trusted proxy).
func IsSecure(ctx context.Context) bool {
	s, _ := ctx.Value(ctxSecure).(bool)
	return s
}

// routeHolder lets inner handlers report the matched route pattern to the
// outer logging/metrics middleware, which sees a different *http.Request.
type routeHolder struct{ pattern string }

func setRoute(ctx context.Context, pattern string) {
	if h, ok := ctx.Value(ctxRoute).(*routeHolder); ok && pattern != "" {
		h.pattern = pattern
	}
}

var validRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func newRequestID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// withRequestID accepts a well-formed inbound X-Request-ID (e.g. from the
// reverse proxy) or generates one, and echoes it in the response.
func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if !validRequestID.MatchString(id) {
			id = newRequestID()
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxRequestID, id)))
	})
}

// clientIP returns the address of the client. Forwarding headers are only
// honored when the direct peer is a trusted proxy; X-Forwarded-For is read
// from right to left and the first untrusted address wins, so clients cannot
// spoof their address by prepending entries.
func clientIP(r *http.Request, trusted []netip.Prefix) (netip.Addr, bool) {
	peer := remoteAddr(r)
	secure := r.TLS != nil
	if !isTrusted(peer, trusted) {
		return peer, secure
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		secure = true
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	var leftmost netip.Addr
	for i := len(hops) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break // malformed chain: stop trusting further entries
		}
		addr = addr.Unmap()
		leftmost = addr
		if !isTrusted(addr, trusted) {
			return addr, secure
		}
	}
	if leftmost.IsValid() {
		return leftmost, secure
	}
	return peer, secure
}

func remoteAddr(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}

func isTrusted(addr netip.Addr, trusted []netip.Prefix) bool {
	if !addr.IsValid() {
		return false
	}
	for _, p := range trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func withClientInfo(trusted []netip.Prefix) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip, secure := clientIP(r, trusted)
			ctx := context.WithValue(r.Context(), ctxClientIP, ip)
			ctx = context.WithValue(ctx, ctxSecure, secure)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// statusRecorder captures status and size for logging and metrics.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController reach Flush etc. (needed for SSE).
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Observer receives one call per finished request (metrics).
type Observer interface {
	ObserveRequest(method, route string, status int, d time.Duration)
}

// withAccessLog logs every request and reports it to the observer. Query
// strings are not logged because they may carry cursors or future tokens.
func withAccessLog(logger *slog.Logger, obs Observer) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			holder := &routeHolder{}
			rec := &statusRecorder{ResponseWriter: w}
			next.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), ctxRoute, holder)))
			if rec.status == 0 {
				rec.status = http.StatusOK
			}
			d := time.Since(start)
			route := holder.pattern
			if route == "" {
				route = "unmatched"
			}
			if obs != nil {
				obs.ObserveRequest(r.Method, route, rec.status, d)
			}
			level := slog.LevelInfo
			switch {
			case rec.status >= 500:
				level = slog.LevelError
			case r.URL.Path == "/healthz" || r.URL.Path == "/readyz":
				level = slog.LevelDebug
			}
			logger.LogAttrs(r.Context(), level, "http request",
				slog.String("method", r.Method),
				slog.String("path", logPath(r.URL.Path)),
				slog.String("route", route),
				slog.Int("status", rec.status),
				slog.Int64("bytes", rec.bytes),
				slog.Duration("duration", d),
				slog.String("client_ip", ClientIPFrom(r.Context()).String()),
				slog.String("request_id", RequestID(r.Context())),
			)
		})
	}
}

// withRecover turns panics into a 500 problem and logs the stack.
func withRecover(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rec := &statusRecorder{ResponseWriter: w}
			defer func() {
				p := recover()
				if p == nil {
					return
				}
				if err, ok := p.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(p)
				}
				logger.ErrorContext(r.Context(), "panic in handler",
					slog.Any("panic", p),
					slog.String("stack", string(debug.Stack())),
					slog.String("request_id", RequestID(r.Context())))
				if rec.status == 0 {
					writeProblem(rec, r, http.StatusInternalServerError, ProblemInternal, "")
				}
			}()
			next.ServeHTTP(rec, r)
		})
	}
}

// Content-Security-Policy for the PWA. The Vite build emits only external
// scripts and stylesheets, so no 'unsafe-inline' or 'unsafe-eval' is needed.
const uiCSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; " +
	"connect-src 'self'; manifest-src 'self'; worker-src 'self'; object-src 'none'; base-uri 'none'; " +
	"frame-ancestors 'none'; form-action 'self'"

// apiCSP applies to JSON, health and error responses, which never render.
const apiCSP = "default-src 'none'; frame-ancestors 'none'"

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		if isUIPath(r.URL.Path) {
			h.Set("Content-Security-Policy", uiCSP)
		} else {
			h.Set("Content-Security-Policy", apiCSP)
		}
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=(), interest-cohort=()")
		if IsSecure(r.Context()) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func isAPIPath(p string) bool { return p == "/api" || strings.HasPrefix(p, "/api/") }

func isHealthPath(p string) bool { return p == "/healthz" || p == "/readyz" }

func isUIPath(p string) bool { return !isAPIPath(p) && !isHealthPath(p) && !isMCPPath(p) }

// logPath keeps secrets that live in a path out of the access log: the
// calendar feed URL is the credential (E19).
func logPath(p string) string {
	if strings.HasPrefix(p, "/api/v1/calendar/") {
		return "/api/v1/calendar/[redacted]"
	}
	return p
}
