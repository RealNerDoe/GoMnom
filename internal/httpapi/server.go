// SPDX-License-Identifier: MPL-2.0

// Package httpapi assembles the HTTP surface: the versioned REST API
// (generated from api/openapi.yaml), health endpoints and, optionally, the
// embedded PWA.
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/RealNerDoe/GoMnom/api"
	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/buildinfo"
	"github.com/RealNerDoe/GoMnom/internal/config"
	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
	"github.com/RealNerDoe/GoMnom/internal/webui"
)

// APIBasePath is the prefix of the versioned API.
const APIBasePath = "/api/v1"

// Deps are the collaborators of the HTTP layer.
type Deps struct {
	Config      config.Config
	DB          *storage.DB
	Service     *service.Service
	Idempotency *storage.IdempotencyStore
	Logger      *slog.Logger
	Observer    Observer // optional (metrics)
	UI          fs.FS    // optional; defaults to the embedded build

	// Sign-in rate limits per client address and per account; defaults
	// are created when nil.
	LoginIPLimiter      *auth.Limiter
	LoginAccountLimiter *auth.Limiter
}

// NewHandler returns the root handler.
func NewHandler(d Deps) http.Handler {
	if d.Logger == nil {
		d.Logger = slog.New(slog.DiscardHandler)
	}
	if d.LoginIPLimiter == nil {
		d.LoginIPLimiter = auth.NewLimiter(20, time.Minute, nil) // 20 at once, then 1/min
	}
	if d.LoginAccountLimiter == nil {
		d.LoginAccountLimiter = auth.NewLimiter(5, 5*time.Minute, nil) // 5 failures, then 1 per 5 min
	}

	health := http.NewServeMux()
	health.HandleFunc("GET /healthz", handleHealthz)
	health.HandleFunc("GET /readyz", readyz(d.DB))

	apiMux := http.NewServeMux()
	srv := &apiServer{deps: d}
	strict := NewStrictHandlerWithOptions(srv, []StrictMiddlewareFunc{withHTTP}, StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeProblem(w, r, http.StatusRequestEntityTooLarge, ProblemPayloadTooLarge, "")
				return
			}
			writeProblem(w, r, http.StatusBadRequest, ProblemBadRequest, err.Error())
		},
		ResponseErrorHandlerFunc: writeServiceError(d.Logger),
	})
	HandlerWithOptions(strict, StdHTTPServerOptions{
		BaseURL:    APIBasePath,
		BaseRouter: apiMux,
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			writeProblem(w, r, http.StatusBadRequest, ProblemBadRequest, err.Error())
		},
	})
	api := problemRouter(apiMux)
	api = withBodyLimit(api)
	if d.Idempotency != nil {
		api = withIdempotency(d.Idempotency, principalScope, d.Logger)(api)
	}
	api = withCSRF(d.Config.PublicBaseURL)(api)
	if d.Service != nil {
		api = withSecondFactorRequirement(d.Service)(api)
		api = withSession(d.Service, d.LoginIPLimiter)(api)
	}

	mcp := newMCPHandler(d, api)

	var ui http.Handler
	if d.Config.UIEnabled {
		fsys := d.UI
		if fsys == nil {
			fsys = webui.Dist()
		}
		ui = webui.Handler(fsys)
	}

	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; {
		case isHealthPath(p):
			w.Header().Set("Cache-Control", "no-store")
			routed(health).ServeHTTP(w, r)
		case isAPIPath(p):
			w.Header().Set("Cache-Control", "no-store")
			api.ServeHTTP(w, r)
		case isMCPPath(p):
			mcp.ServeHTTP(w, r)
		case ui != nil:
			setRoute(r.Context(), "ui")
			ui.ServeHTTP(w, r)
		default:
			// Headless mode: no PWA routes at all, not even a fallback page.
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "not found", http.StatusNotFound)
		}
	})

	var h http.Handler = root
	h = withSecurityHeaders(h)
	h = withRecover(d.Logger)(h)
	h = withAccessLog(d.Logger, d.Observer)(h)
	h = withClientInfo(d.Config.TrustedProxies)(h)
	h = withRequestID(h)
	return h
}

// principalScope namespaces idempotency keys per user, so two users can
// pick the same key independently.
func principalScope(r *http.Request) string {
	if p, ok := PrincipalFrom(r.Context()); ok {
		return "user:" + p.User.ID
	}
	// Each service account has its own key space; a shared one would make
	// agents collide on common keys (422) or replay each other's responses.
	if t, ok := ServiceFrom(r.Context()); ok {
		return "service:" + t.Account.ID
	}
	return anonymousScope
}

// anonymousScope is the scope of requests without session or token; they
// are not made idempotent.
const anonymousScope = "anonymous"

// routed reports the matched mux pattern to the access log.
func routed(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r)
		setRoute(r.Context(), r.Pattern)
	})
}

// problemRouter serves mux and turns its plain-text 404/405 replies into
// problem details so API clients always receive JSON errors.
func problemRouter(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, pattern := mux.Handler(r)
		if pattern != "" {
			routed(mux).ServeHTTP(w, r)
			return
		}
		probe := &headerProbe{header: http.Header{}}
		h.ServeHTTP(probe, r)
		switch probe.status {
		case http.StatusMethodNotAllowed:
			w.Header().Set("Allow", probe.header.Get("Allow"))
			writeProblem(w, r, http.StatusMethodNotAllowed, ProblemMethodNotAllowed, "")
		case http.StatusMovedPermanently, http.StatusPermanentRedirect, http.StatusTemporaryRedirect:
			// Path cleaning redirects (e.g. double slashes) are passed through.
			w.Header().Set("Location", probe.header.Get("Location"))
			w.WriteHeader(probe.status)
		default:
			writeProblem(w, r, http.StatusNotFound, ProblemNotFound, "No API endpoint matches this path.")
		}
	})
}

// headerProbe records status and headers of a mux fallback handler and
// discards its body.
type headerProbe struct {
	header http.Header
	status int
}

func (p *headerProbe) Header() http.Header         { return p.header }
func (p *headerProbe) Write(b []byte) (int, error) { return len(b), nil }
func (p *headerProbe) WriteHeader(code int) {
	if p.status == 0 {
		p.status = code
	}
}

func handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// readyz checks that the database answers and is fully migrated.
func readyz(db *storage.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body := map[string]any{"status": "ok", "version": buildinfo.Version, "schemaVersion": 0}
		status := http.StatusOK
		v, err := storage.SchemaVersion(r.Context(), db.R)
		switch {
		case err != nil:
			body["status"], status = "database unavailable", http.StatusServiceUnavailable
		case v != storage.LatestVersion():
			body["status"], status = "database not migrated", http.StatusServiceUnavailable
		}
		body["schemaVersion"] = v
		writeJSON(w, status, body)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// apiServer implements the generated StrictServerInterface.
type apiServer struct{ deps Deps }

var _ StrictServerInterface = (*apiServer)(nil)

// apiContractVersion is info.version of the embedded OpenAPI document.
var apiContractVersion = func() string {
	for _, line := range strings.Split(string(api.Spec), "\n") {
		if v, ok := strings.CutPrefix(line, "  version: "); ok {
			return strings.TrimSpace(v)
		}
	}
	return "unknown"
}()

func (s *apiServer) GetSystemInfo(ctx context.Context, _ GetSystemInfoRequestObject) (GetSystemInfoResponseObject, error) {
	v, err := storage.SchemaVersion(ctx, s.deps.DB.R)
	if err != nil {
		return nil, err
	}
	info := SystemInfo{
		Version:       buildinfo.Version,
		ApiVersion:    apiContractVersion,
		SchemaVersion: v,
		UiEnabled:     s.deps.Config.UIEnabled,
	}
	if s.deps.Service != nil {
		if on, _, resource := s.deps.Service.OAuthEnabled(); on {
			info.McpUrl = &resource
		}
	}
	return GetSystemInfo200JSONResponse{Body: info}, nil
}

func (s *apiServer) GetOpenAPISpec(context.Context, GetOpenAPISpecRequestObject) (GetOpenAPISpecResponseObject, error) {
	return GetOpenAPISpec200ApplicationyamlResponse{Body: bytes.NewReader(api.Spec), ContentLength: int64(len(api.Spec))}, nil
}

// Request body limits. Recipe imports carry many recipes at once.
const (
	maxBody       = 1 << 20
	maxImportBody = 4 << 20
)

// withBodyLimit caps request bodies so a client cannot make the server
// buffer arbitrary amounts of JSON.
func withBodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := int64(maxBody)
		if strings.HasSuffix(r.URL.Path, "/recipes/import") {
			limit = maxImportBody
		}
		if r.ContentLength > limit {
			writeProblem(w, r, http.StatusRequestEntityTooLarge, ProblemPayloadTooLarge, "")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}
