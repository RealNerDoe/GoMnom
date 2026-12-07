// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Cookie names. The __Host- prefix requires Secure, Path=/ and no Domain,
// which binds the cookie to exactly this origin; it is used whenever the
// connection is HTTPS or the host is a loopback address (browsers treat
// those as secure contexts). Plain-HTTP LAN deployments fall back to the
// unprefixed name.
const (
	cookieSecure   = "__Host-gomnom_session"
	cookieInsecure = "gomnom_session"
	csrfHeader     = "X-CSRF-Token"
)

// Principal is the authenticated caller of a request.
type Principal struct {
	User    storage.User
	Session storage.Session
}

type ctxPrincipalKey struct{}

// PrincipalFrom returns the caller, if any.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxPrincipalKey{}).(Principal)
	return p, ok
}

// requireUser demands a signed-in person. Service accounts get 403: they
// may never act as a user (vote, manage members, change accounts).
func requireUser(ctx context.Context) (Principal, error) {
	p, ok := PrincipalFrom(ctx)
	if !ok {
		if _, isService := ServiceFrom(ctx); isService {
			return p, service.ErrForbidden
		}
		return p, service.ErrUnauthenticated
	}
	return p, nil
}

type ctxServiceKey struct{}

// ServiceFrom returns the service account token of a bearer request.
func ServiceFrom(ctx context.Context) (storage.ServiceToken, bool) {
	t, ok := ctx.Value(ctxServiceKey{}).(storage.ServiceToken)
	return t, ok
}

// bearerToken extracts the token of an "Authorization: Bearer" header. ok
// is false when the header is absent; a present but malformed header
// returns ok=true and an empty token.
func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return "", false
	}
	scheme, token, found := strings.Cut(h, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", true
	}
	return strings.TrimSpace(token), true
}

type ctxHTTPKey struct{}

type httpPair struct {
	w http.ResponseWriter
	r *http.Request
}

// withHTTP exposes the writer and request to strict handlers, which need
// them for cookies and headers outside the generated response types.
func withHTTP(f StrictHandlerFunc, _ string) StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req any) (any, error) {
		return f(context.WithValue(ctx, ctxHTTPKey{}, httpPair{w: w, r: r}), w, r, req)
	}
}

func httpFrom(ctx context.Context) (http.ResponseWriter, *http.Request) {
	p, _ := ctx.Value(ctxHTTPKey{}).(httpPair)
	return p.w, p.r
}

func secureContext(r *http.Request) bool {
	if IsSecure(r.Context()) {
		return true
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	c := &http.Cookie{Name: cookieInsecure, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Expires: expires, MaxAge: int(time.Until(expires).Seconds())}
	if secureContext(r) {
		c.Name, c.Secure = cookieSecure, true
	}
	http.SetCookie(w, c)
}

func clearSessionCookies(w http.ResponseWriter, r *http.Request) {
	for _, name := range []string{cookieSecure, cookieInsecure} {
		c := &http.Cookie{Name: name, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1}
		if name == cookieSecure {
			if !secureContext(r) {
				continue
			}
			c.Secure = true
		}
		http.SetCookie(w, c)
	}
}

func sessionToken(r *http.Request) string {
	for _, name := range []string{cookieSecure, cookieInsecure} {
		if c, err := r.Cookie(name); err == nil && c.Value != "" {
			return c.Value
		}
	}
	return ""
}

// withSession resolves the session cookie. Invalid or expired cookies are
// treated as anonymous; endpoints that need a user answer 401.
func withSession(svc *service.Service, limiter *auth.Limiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Bearer requests never use cookies (no confused deputy between
			// a browser session and a service token).
			if bearer, present := bearerToken(r); present {
				authenticate := svc.AuthenticateToken
				if strings.HasPrefix(bearer, service.OAuthAccessPrefix) && mcpInternal(r.Context()) {
					// OAuth access tokens are bound to the MCP endpoint (ADR 0013);
					// on the REST API directly they are invalid.
					authenticate = svc.AuthenticateOAuth
				}
				t, err := authenticate(r.Context(), bearer)
				if err != nil {
					if !errors.Is(err, service.ErrInvalidToken) {
						writeProblem(w, r, http.StatusServiceUnavailable, ProblemUnavailable, "")
						return
					}
					if limiter != nil {
						limiter.Allow(ClientIPFrom(r.Context()).String())
					}
					w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
					writeProblem(w, r, http.StatusUnauthorized, ProblemInvalidToken, "")
					return
				}
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxServiceKey{}, t)))
				return
			}
			token := sessionToken(r)
			if token == "" || len(token) > 128 {
				next.ServeHTTP(w, r)
				return
			}
			sess, user, err := svc.Authenticate(r.Context(), token)
			if err != nil {
				if !errors.Is(err, service.ErrUnauthenticated) {
					writeProblem(w, r, http.StatusServiceUnavailable, ProblemUnavailable, "")
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxPrincipalKey{}, Principal{User: user, Session: sess})))
		})
	}
}

// withCSRF protects cookie-authenticated state changes: the request must
// carry the session's CSRF token and must not come from another site.
// Unauthenticated unsafe requests (sign-in) get the origin check only.
func withCSRF(publicBase *url.URL) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, isService := ServiceFrom(r.Context()); !isUnsafe(r.Method) || isService {
				// Bearer tokens are never sent automatically by browsers,
				// so cross-site forgery does not apply to them.
				next.ServeHTTP(w, r)
				return
			}
			if !sameOrigin(r, publicBase) {
				writeProblem(w, r, http.StatusForbidden, ProblemCSRF, "Cross-site requests are not allowed.")
				return
			}
			if p, ok := PrincipalFrom(r.Context()); ok && !auth.Equal(r.Header.Get(csrfHeader), p.Session.CSRFToken) {
				writeProblem(w, r, http.StatusForbidden, ProblemCSRF, "Missing or wrong X-CSRF-Token header.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// sameOrigin uses Fetch Metadata and Origin when the browser sends them.
// Non-browser clients send neither and are still bound by the CSRF token.
func sameOrigin(r *http.Request, publicBase *url.URL) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	return publicBase != nil && strings.EqualFold(u.Host, publicBase.Host)
}
