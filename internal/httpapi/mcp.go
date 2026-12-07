// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/buildinfo"
	"github.com/RealNerDoe/GoMnom/internal/mcpagent"
	"github.com/RealNerDoe/GoMnom/internal/service"
)

// Remote MCP endpoint and its OAuth authorization server (ADR 0013).
//
//	POST /mcp                                     Streamable HTTP, JSON answers, no sessions
//	GET  /.well-known/oauth-protected-resource[/mcp]  RFC 9728
//	GET  /.well-known/oauth-authorization-server  RFC 8414
//	POST /oauth/register                          RFC 7591 (public clients)
//	GET  /oauth/authorize                         authorization code + PKCE, consent in the PWA (/connect)
//	POST /oauth/token                             code and refresh token grants
//	POST /oauth/revoke                            RFC 7009
//
// Tools run as in-process requests against the REST API with the caller's
// bearer token, so scopes, roles, validation and audit are the API's.

const (
	mcpPath         = "/mcp"
	maxMCPBody      = 1 << 20
	maxOAuthBody    = 64 << 10
	internalMCPBase = "http://gomnom.internal"
)

func isMCPPath(p string) bool {
	return p == mcpPath || strings.HasPrefix(p, "/oauth/") || strings.HasPrefix(p, "/.well-known/oauth-")
}

type ctxMCPInternalKey struct{}

// mcpInternal reports whether a request is a tool call from the MCP
// endpoint. Only those may use OAuth access tokens: the tokens are bound
// to the MCP resource (audience), not to the REST API.
func mcpInternal(ctx context.Context) bool {
	v, _ := ctx.Value(ctxMCPInternalKey{}).(bool)
	return v
}

type mcpHandler struct {
	svc        *service.Service
	api        http.Handler
	publicHost string
	consent    string // URL of the consent page in the PWA
	callLimit  *auth.Limiter
	regLimit   *auth.Limiter
	tokenLimit *auth.Limiter
}

func newMCPHandler(d Deps, api http.Handler) *mcpHandler {
	h := &mcpHandler{svc: d.Service, api: api,
		callLimit:  auth.NewLimiter(120, 500*time.Millisecond, nil), // per token: 120 at once, then 2/s
		regLimit:   auth.NewLimiter(10, 6*time.Minute, nil),         // per address: 10 at once, then 10/h
		tokenLimit: auth.NewLimiter(30, 2*time.Second, nil)}         // per address
	if d.Config.PublicBaseURL != nil {
		h.publicHost = d.Config.PublicBaseURL.Host
	}
	front := d.Config.PublicBaseURL
	if d.Config.FrontendURL != nil {
		front = d.Config.FrontendURL
	}
	if front != nil {
		h.consent = strings.TrimRight(front.String(), "/") + "/connect"
	}
	return h
}

func (h *mcpHandler) enabled() (bool, string, string) {
	if h.svc == nil {
		return false, "", ""
	}
	return h.svc.OAuthEnabled()
}

func (h *mcpHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	on, _, _ := h.enabled()
	if !on {
		setRoute(r.Context(), "mcp-disabled")
		writeProblem(w, r, http.StatusNotFound, ProblemNotFound, "The MCP endpoint is not enabled on this instance.")
		return
	}
	p := r.URL.Path
	if p != mcpPath && corsPreflight(w, r) {
		setRoute(r.Context(), "OPTIONS "+p)
		return
	}
	switch p {
	case mcpPath:
		setRoute(r.Context(), "mcp")
		h.serveMCP(w, r)
	case "/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp":
		setRoute(r.Context(), "GET /.well-known/oauth-protected-resource")
		h.resourceMetadata(w, r)
	case "/.well-known/oauth-authorization-server":
		setRoute(r.Context(), "GET /.well-known/oauth-authorization-server")
		h.serverMetadata(w, r)
	case "/oauth/register":
		setRoute(r.Context(), "POST /oauth/register")
		h.register(w, r)
	case "/oauth/authorize":
		setRoute(r.Context(), "GET /oauth/authorize")
		h.authorize(w, r)
	case "/oauth/token":
		setRoute(r.Context(), "POST /oauth/token")
		h.token(w, r)
	case "/oauth/revoke":
		setRoute(r.Context(), "POST /oauth/revoke")
		h.revoke(w, r)
	default:
		setRoute(r.Context(), "unmatched")
		writeProblem(w, r, http.StatusNotFound, ProblemNotFound, "")
	}
}

// corsPreflight lets browser-based clients read metadata and use the
// token endpoints. These endpoints never use cookies, so any origin may
// call them.
func corsPreflight(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if r.Method != http.MethodOptions {
		return false
	}
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, MCP-Protocol-Version")
	w.Header().Set("Access-Control-Max-Age", "600")
	w.WriteHeader(http.StatusNoContent)
	return true
}

func methodOnly(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	w.Header().Set("Allow", method)
	writeProblem(w, r, http.StatusMethodNotAllowed, ProblemMethodNotAllowed, "")
	return false
}

func (h *mcpHandler) resourceMetadata(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	_, issuer, resource := h.enabled()
	w.Header().Set("Cache-Control", "public, max-age=3600")
	writeJSON(w, http.StatusOK, map[string]any{
		"resource": resource, "authorization_servers": []string{issuer}, "scopes_supported": service.MCPScopes,
		"bearer_methods_supported": []string{"header"}, "resource_name": "GoMnom",
		"resource_documentation": "https://github.com/RealNerDoe/GoMnom/blob/canon/docs/en/ai-apps.md",
	})
}

func (h *mcpHandler) serverMetadata(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	_, issuer, _ := h.enabled()
	w.Header().Set("Cache-Control", "public, max-age=3600")
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         issuer,
		"authorization_endpoint":                         issuer + "/oauth/authorize",
		"token_endpoint":                                 issuer + "/oauth/token",
		"registration_endpoint":                          issuer + "/oauth/register",
		"revocation_endpoint":                            issuer + "/oauth/revoke",
		"scopes_supported":                               service.MCPScopes,
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	})
}

// oauthError writes an RFC 6749 error answer.
func oauthError(w http.ResponseWriter, err error) {
	var oe *service.OAuthError
	if !errors.As(err, &oe) {
		oe = &service.OAuthError{Code: "server_error", Description: "internal error"}
		if errors.Is(err, service.ErrOAuthDisabled) {
			oe = &service.OAuthError{Code: "invalid_request", Description: err.Error()}
		}
	}
	status := http.StatusBadRequest
	switch oe.Code {
	case "invalid_client":
		status = http.StatusUnauthorized
	case "server_error":
		status = http.StatusInternalServerError
	case "temporarily_unavailable", "slow_down":
		status = http.StatusServiceUnavailable
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, map[string]string{"error": oe.Code, "error_description": oe.Description})
}

func (h *mcpHandler) limited(w http.ResponseWriter, r *http.Request, l *auth.Limiter) bool {
	if ok, _ := l.Allow(ClientIPFrom(r.Context()).String()); ok {
		return false
	}
	oauthError(w, &service.OAuthError{Code: "slow_down", Description: "too many requests, please wait"})
	return true
}

func (h *mcpHandler) register(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) || h.limited(w, r, h.regLimit) {
		return
	}
	var reg service.ClientRegistration
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxOAuthBody)).Decode(&reg); err != nil {
		oauthError(w, &service.OAuthError{Code: "invalid_client_metadata", Description: "the body must be a JSON object"})
		return
	}
	c, err := h.svc.RegisterClient(r.Context(), reg)
	if err != nil {
		oauthError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id": c.ID, "client_id_issued_at": c.CreatedAt.Unix(), "client_name": c.Name, "redirect_uris": c.RedirectURIs,
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

func (h *mcpHandler) authorize(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	q := r.URL.Query()
	id, err := h.svc.StartAuthorization(r.Context(), service.AuthorizeParams{
		ClientID: q.Get("client_id"), RedirectURI: q.Get("redirect_uri"), ResponseType: q.Get("response_type"),
		State: q.Get("state"), Scope: q.Get("scope"), CodeChallenge: q.Get("code_challenge"),
		CodeChallengeMethod: q.Get("code_challenge_method"), Resource: q.Get("resource")})
	var redirect *service.AuthorizeRedirectError
	var oe *service.OAuthError
	switch {
	case err == nil:
		http.Redirect(w, r, h.consent+"?request="+url.QueryEscape(id), http.StatusFound)
	case errors.As(err, &redirect):
		_, issuer, _ := h.enabled()
		http.Redirect(w, r, redirect.RedirectURL(issuer), http.StatusFound)
	case errors.As(err, &oe):
		// Never redirect to an unverified URI: show the problem instead.
		authorizeErrorPage(w, oe.Description)
	default:
		writeProblem(w, r, http.StatusInternalServerError, ProblemInternal, "")
	}
}

func authorizeErrorPage(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = io.WriteString(w, `<!doctype html><html lang="de"><meta charset="utf-8"><title>GoMnom</title>`+
		`<body style="font-family:sans-serif;max-width:40rem;margin:3rem auto;padding:0 1rem">`+
		`<h1>Die App konnte nicht verbunden werden</h1>`+
		`<p>Starte die Verbindung in der App neu. Klappt es weiterhin nicht, unterstützt die App GoMnom vielleicht noch nicht.</p>`+
		`<h1 lang="en">The app could not be connected</h1>`+
		`<p lang="en">Start the connection again from the app. If it keeps failing, the app may not support GoMnom yet.</p>`+
		`<p><code>`+html.EscapeString(msg)+`</code></p></body></html>`)
}

// clientIDFrom reads the client ID: from the form, from HTTP Basic
// authentication (the secret is ignored, every client is public) or from a
// client assertion.
func clientIDFrom(r *http.Request) string {
	if id := r.PostForm.Get("client_id"); id != "" {
		return id
	}
	if user, _, ok := r.BasicAuth(); ok {
		if u, err := url.QueryUnescape(user); err == nil {
			return u
		}
	}
	// private_key_jwt without client_id: the assertion's issuer is the
	// client. The signature is not checked; PKCE binds the code anyway.
	if a := r.PostForm.Get("client_assertion"); a != "" {
		parts := strings.Split(a, ".")
		if len(parts) == 3 {
			if raw, err := base64.RawURLEncoding.DecodeString(parts[1]); err == nil {
				var claims struct {
					Iss string `json:"iss"`
				}
				if json.Unmarshal(raw, &claims) == nil {
					return claims.Iss
				}
			}
		}
	}
	return ""
}

func parseOAuthForm(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		oauthError(w, &service.OAuthError{Code: "invalid_request", Description: "use application/x-www-form-urlencoded"})
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxOAuthBody)
	if err := r.ParseForm(); err != nil {
		oauthError(w, &service.OAuthError{Code: "invalid_request", Description: "malformed form"})
		return false
	}
	return true
}

func (h *mcpHandler) token(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) || h.limited(w, r, h.tokenLimit) || !parseOAuthForm(w, r) {
		return
	}
	f := r.PostForm
	clientID := clientIDFrom(r)
	if clientID == "" {
		oauthError(w, &service.OAuthError{Code: "invalid_client", Description: "client_id is required"})
		return
	}
	var res service.TokenResponse
	var err error
	switch f.Get("grant_type") {
	case "authorization_code":
		res, err = h.svc.ExchangeCode(r.Context(), clientID, f.Get("code"), f.Get("redirect_uri"), f.Get("code_verifier"), f.Get("resource"))
	case "refresh_token":
		res, err = h.svc.RefreshTokens(r.Context(), clientID, f.Get("refresh_token"), f.Get("resource"))
	default:
		err = &service.OAuthError{Code: "unsupported_grant_type", Description: "use authorization_code or refresh_token"}
	}
	if err != nil {
		oauthError(w, err)
		return
	}
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, res)
}

func (h *mcpHandler) revoke(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) || h.limited(w, r, h.tokenLimit) || !parseOAuthForm(w, r) {
		return
	}
	if err := h.svc.RevokeOAuthToken(r.Context(), clientIDFrom(r), r.PostForm.Get("token")); err != nil {
		oauthError(w, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// challenge answers 401 with the pointer to the resource metadata, which
// starts the OAuth flow in MCP clients.
func (h *mcpHandler) challenge(w http.ResponseWriter, r *http.Request, invalid bool) {
	_, issuer, _ := h.enabled()
	v := `Bearer resource_metadata="` + issuer + `/.well-known/oauth-protected-resource/mcp"`
	if invalid {
		v += `, error="invalid_token"`
	}
	w.Header().Set("WWW-Authenticate", v)
	writeRPCError(w, http.StatusUnauthorized, -32001, "authentication required")
}

func writeRPCError(w http.ResponseWriter, status, code int, msg string) {
	writeJSON(w, status, map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": code, "message": msg}})
}

func (h *mcpHandler) serveMCP(w http.ResponseWriter, r *http.Request) {
	// DNS rebinding protection: browsers send Origin; it must be ours.
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || (u.Host != r.Host && (h.publicHost == "" || u.Host != h.publicHost)) {
			writeRPCError(w, http.StatusForbidden, -32600, "origin not allowed")
			return
		}
	}
	if r.Method != http.MethodPost {
		// No server-initiated streams and no sessions: GET and DELETE are 405.
		w.Header().Set("Allow", http.MethodPost)
		writeRPCError(w, http.StatusMethodNotAllowed, -32600, "use POST")
		return
	}
	bearer, present := bearerToken(r)
	if !present || bearer == "" {
		h.challenge(w, r, present)
		return
	}
	var tokenID string
	switch {
	case strings.HasPrefix(bearer, service.OAuthAccessPrefix):
		t, err := h.svc.AuthenticateOAuth(r.Context(), bearer)
		if err != nil {
			h.authFailed(w, r, err)
			return
		}
		tokenID = t.Account.ID
	default:
		t, err := h.svc.AuthenticateToken(r.Context(), bearer)
		if err != nil {
			h.authFailed(w, r, err)
			return
		}
		tokenID = t.Account.ID
	}
	if ok, _ := h.callLimit.Allow(tokenID); !ok {
		w.Header().Set("Retry-After", "1")
		writeRPCError(w, http.StatusTooManyRequests, -32000, "too many requests, please wait")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMCPBody))
	if err != nil {
		writeRPCError(w, http.StatusRequestEntityTooLarge, -32600, "request too large")
		return
	}
	body = bytes.TrimSpace(body)
	if len(body) > 0 && body[0] == '[' {
		writeRPCError(w, http.StatusBadRequest, -32600, "batches are not supported")
		return
	}
	srv := &mcpagent.Server{BaseURL: internalMCPBase, Token: bearer, Version: buildinfo.Version,
		HTTP: &http.Client{Transport: inProcess{api: h.api}}}
	out, ok := srv.HandleMessage(r.Context(), body)
	if !ok {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

func (h *mcpHandler) authFailed(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, service.ErrInvalidToken) {
		h.challenge(w, r, true)
		return
	}
	writeRPCError(w, http.StatusServiceUnavailable, -32603, "temporarily unavailable")
}

// inProcess sends the tool calls of the MCP adapter straight to the API
// handler. The requests derive from the /mcp request's context, so they
// keep its client address and request ID; they are marked as MCP calls
// and do not overwrite the route the access log reports ("mcp").
type inProcess struct {
	api http.Handler
}

func (t inProcess) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := context.WithValue(req.Context(), ctxMCPInternalKey{}, true)
	ctx = context.WithValue(ctx, ctxRoute, nil)
	in := req.Clone(ctx)
	in.RequestURI = in.URL.RequestURI()
	in.RemoteAddr = "127.0.0.1:0"
	rec := &memWriter{header: http.Header{}}
	t.api.ServeHTTP(rec, in)
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	return &http.Response{StatusCode: rec.status, Status: http.StatusText(rec.status), Header: rec.header,
		Body: io.NopCloser(&rec.body), ContentLength: int64(rec.body.Len()), Request: req, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1}, nil
}

// memWriter collects an in-process response.
type memWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (m *memWriter) Header() http.Header { return m.header }
func (m *memWriter) Write(b []byte) (int, error) {
	if m.status == 0 {
		m.status = http.StatusOK
	}
	if m.body.Len()+len(b) > 8<<20 {
		return 0, errors.New("response too large")
	}
	return m.body.Write(b)
}
func (m *memWriter) WriteHeader(code int) {
	if m.status == 0 {
		m.status = code
	}
}
