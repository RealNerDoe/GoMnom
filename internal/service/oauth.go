// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/netguard"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// OAuth for the remote MCP endpoint (ADR 0013). GoMnom is its own
// authorization server: MCP clients act on behalf of a person, in one
// household, with the scopes the person consented to, never beyond the
// person's role.

// Token prefixes and lifetimes.
const (
	OAuthAccessPrefix  = "gmo_"
	OAuthRefreshPrefix = "gmr_"
	oauthCodePrefix    = "gmz_"

	OAuthAccessTTL  = time.Hour
	OAuthRefreshTTL = 30 * 24 * time.Hour
	oauthCodeTTL    = 5 * time.Minute
	oauthRequestTTL = 10 * time.Minute

	oauthMetadataTTL  = 24 * time.Hour // client metadata documents are fetched again after this
	oauthRetention    = 7 * 24 * time.Hour
	oauthClientGrace  = 30 * 24 * time.Hour // clients without a grant are removed after this
	maxOAuthClients   = 1000
	maxRedirectURIs   = 10
	maxClientName     = 100
	maxOAuthState     = 500
	maxClientMetadata = 64 << 10
)

// MCPScopes are the scopes an MCP client can ask for, in display order.
var MCPScopes = []string{ScopeRecipesRead, ScopeRecipesWrite, ScopeCalendarRead, ScopeShoppingRead, ScopeShoppingWrite, ScopeNutritionWrite, ScopePricesWrite,
	ScopePricesEstimate, ScopeJobsClaim, ScopeJobsComplete}

// jobScope reports whether a scope needs the right to manage agents.
func jobScope(s string) bool { return s == ScopeJobsClaim || s == ScopeJobsComplete }

// OAuthError is an error of the OAuth protocol (RFC 6749 section 5.2).
type OAuthError struct {
	Code        string // e.g. invalid_request, invalid_grant
	Description string
}

func (e *OAuthError) Error() string { return e.Code + ": " + e.Description }

func oauthErr(code, desc string) error { return &OAuthError{Code: code, Description: desc} }

// ErrOAuthDisabled means the remote MCP endpoint and its OAuth server are off.
var ErrOAuthDisabled = errors.New("the MCP endpoint is not enabled on this instance")

type oauthRuntime struct {
	enabled  bool
	issuer   string // public base URL without trailing slash
	resource string // issuer + "/mcp"
	fetcher  *netguard.Fetcher
}

// ConfigureOAuth enables the authorization server. base is the public
// base URL (issuer); fetcher loads client metadata documents and may be
// nil (a default SSRF-safe fetcher is used).
func (s *Service) ConfigureOAuth(enabled bool, base *url.URL, fetcher *netguard.Fetcher) {
	if !enabled || base == nil {
		s.oauth = oauthRuntime{}
		return
	}
	if fetcher == nil {
		fetcher = netguard.New(netguard.Options{MaxBytes: maxClientMetadata, Timeout: 5 * time.Second, MaxRedirects: 1,
			UserAgent: "GoMnom OAuth client metadata"})
	}
	issuer := strings.TrimRight(base.String(), "/")
	s.oauth = oauthRuntime{enabled: true, issuer: issuer, resource: issuer + "/mcp", fetcher: fetcher}
}

// OAuthEnabled reports whether the remote MCP endpoint is on, with its
// issuer and resource URLs.
func (s *Service) OAuthEnabled() (enabled bool, issuer, resource string) {
	return s.oauth.enabled, s.oauth.issuer, s.oauth.resource
}

// ClientRegistration is the metadata of a dynamic registration (RFC 7591).
type ClientRegistration struct {
	ClientName              string   `json:"client_name"`
	ClientURI               string   `json:"client_uri"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

// loopback reports whether host is a loopback name or address.
func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// validRedirect accepts https URLs and http URLs on loopback (native apps
// such as Claude Code, RFC 8252). Custom schemes and fragments are refused.
func validRedirect(raw string) bool {
	if len(raw) > 2000 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Fragment != "" || u.User != nil || u.Opaque != "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		return loopback(u.Hostname())
	}
	return false
}

// redirectMatches compares a requested redirect URI with the registered
// ones: exactly, except that the port of loopback URIs may vary.
func redirectMatches(registered []string, given string) bool {
	if slices.Contains(registered, given) {
		return true
	}
	g, err := url.Parse(given)
	if err != nil || g.Scheme != "http" || !loopback(g.Hostname()) {
		return false
	}
	for _, r := range registered {
		u, err := url.Parse(r)
		if err == nil && u.Scheme == "http" && u.Hostname() == g.Hostname() && u.Path == g.Path && u.RawQuery == g.RawQuery {
			return true
		}
	}
	return false
}

func cleanClientName(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "MCP client"
	}
	if utf8.RuneCountInString(name) > maxClientName {
		name = string([]rune(name)[:maxClientName])
	}
	return name
}

func cleanClientURI(raw string) string {
	u, err := url.Parse(raw)
	if raw == "" || len(raw) > 500 || err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	return u.String()
}

// usableRedirects keeps the redirect URIs GoMnom accepts. Clients often
// list more (custom schemes for desktop apps); those are ignored instead
// of rejecting the whole client.
func usableRedirects(uris []string) []string {
	out := []string{}
	for _, u := range uris {
		if validRedirect(u) && !slices.Contains(out, u) {
			out = append(out, u)
		}
		if len(out) == maxRedirectURIs {
			break
		}
	}
	return out
}

// checkClientMetadata needs at least one usable redirect URI. Everything
// else is GoMnom's decision (RFC 7591 section 3.2.1): every client is a
// public client with PKCE (token_endpoint_auth_method none, grant types
// authorization_code and refresh_token), whatever it declares. A declared
// secret-based method only means the client would also authenticate;
// PKCE already binds the code to the client that asked for it.
func checkClientMetadata(c *ClientRegistration) error {
	if len(c.RedirectURIs) > 100 {
		return oauthErr("invalid_redirect_uri", "too many redirect URIs")
	}
	c.RedirectURIs = usableRedirects(c.RedirectURIs)
	if len(c.RedirectURIs) == 0 {
		return oauthErr("invalid_redirect_uri", "at least one redirect URI must use https, or http on a loopback address")
	}
	return nil
}

// RegisterClient registers a public client dynamically.
func (s *Service) RegisterClient(ctx context.Context, c ClientRegistration) (storage.OAuthClient, error) {
	if !s.oauth.enabled {
		return storage.OAuthClient{}, ErrOAuthDisabled
	}
	if err := checkClientMetadata(&c); err != nil {
		return storage.OAuthClient{}, err
	}
	now := s.now()
	client := storage.OAuthClient{ID: "mcp_" + strings.ReplaceAll(storage.NewID(), "-", ""), Name: cleanClientName(c.ClientName),
		ClientURI: cleanClientURI(c.ClientURI), RedirectURIs: c.RedirectURIs, Kind: "registered", CreatedAt: now}
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		n, err := storage.CountOAuthClients(ctx, tx)
		if err != nil {
			return err
		}
		if n >= maxOAuthClients {
			return oauthErr("temporarily_unavailable", "too many registered clients")
		}
		return storage.UpsertOAuthClient(ctx, tx, client)
	})
	if err == nil {
		s.log.InfoContext(ctx, "oauth client registered", "client_id", client.ID, "name", client.Name)
	}
	return client, err
}

// resolveClient finds a registered client, or loads a client metadata
// document when the client ID is an https URL.
func (s *Service) resolveClient(ctx context.Context, clientID string) (storage.OAuthClient, error) {
	if clientID == "" || len(clientID) > 500 {
		return storage.OAuthClient{}, oauthErr("invalid_client", "unknown client")
	}
	if !strings.HasPrefix(clientID, "https://") {
		c, err := storage.GetOAuthClient(ctx, s.db.R, clientID)
		if errors.Is(err, storage.ErrNotFound) {
			return c, oauthErr("invalid_client", "unknown client")
		}
		return c, err
	}
	now := s.now()
	c, err := storage.GetOAuthClient(ctx, s.db.R, clientID)
	if err == nil && c.FetchedAt != nil && now.Sub(*c.FetchedAt) < oauthMetadataTTL {
		return c, nil
	}
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return c, err
	}
	meta, ferr := s.fetchClientMetadata(ctx, clientID)
	if ferr != nil {
		s.log.WarnContext(ctx, "oauth client metadata", "client_id", clientID, "error", ferr.Error())
		return storage.OAuthClient{}, oauthErr("invalid_client", "the client metadata document could not be loaded")
	}
	if err := checkClientMetadata(&meta); err != nil {
		var oe *OAuthError
		desc := "invalid client metadata"
		if errors.As(err, &oe) {
			desc = oe.Description
		}
		return storage.OAuthClient{}, oauthErr("invalid_client", desc)
	}
	created := now
	if c.ID != "" {
		created = c.CreatedAt
	}
	c = storage.OAuthClient{ID: clientID, Name: cleanClientName(meta.ClientName), ClientURI: cleanClientURI(meta.ClientURI),
		RedirectURIs: meta.RedirectURIs, Kind: "metadata", CreatedAt: created, FetchedAt: &now}
	if err := storage.UpsertOAuthClient(ctx, s.db.W, c); err != nil {
		return c, err
	}
	return c, nil
}

func (s *Service) fetchClientMetadata(ctx context.Context, clientID string) (ClientRegistration, error) {
	var meta ClientRegistration
	u, err := url.Parse(clientID)
	if err != nil || u.Path == "" || u.Path == "/" || u.Fragment != "" || u.User != nil {
		return meta, errors.New("client ID is not a valid metadata URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, clientID, nil)
	if err != nil {
		return meta, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.oauth.fetcher.Do(req)
	if err != nil {
		return meta, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return meta, errors.New("metadata document answered " + resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxClientMetadata+1))
	if err != nil {
		return meta, err
	}
	if len(data) > maxClientMetadata {
		return meta, errors.New("metadata document too large")
	}
	var doc struct {
		ClientRegistration
		ClientID string `json:"client_id"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return meta, errors.New("metadata document is not JSON")
	}
	if doc.ClientID != clientID {
		return meta, errors.New("client_id in the document does not match its URL")
	}
	return doc.ClientRegistration, nil
}

// AuthorizeParams are the query parameters of /oauth/authorize.
type AuthorizeParams struct {
	ClientID, RedirectURI, ResponseType, State, Scope, CodeChallenge, CodeChallengeMethod, Resource string
}

// AuthorizeRedirectError is an authorization error that is reported to
// the client through its redirect URI.
type AuthorizeRedirectError struct {
	RedirectURI, State string
	Err                *OAuthError
}

func (e *AuthorizeRedirectError) Error() string { return e.Err.Error() }

// RedirectURL builds the error redirect.
func (e *AuthorizeRedirectError) RedirectURL(issuer string) string {
	q := url.Values{"error": {e.Err.Code}, "error_description": {e.Err.Description}, "iss": {issuer}}
	if e.State != "" {
		q.Set("state", e.State)
	}
	return appendQuery(e.RedirectURI, q)
}

func appendQuery(raw string, q url.Values) string {
	sep := "?"
	if strings.Contains(raw, "?") {
		sep = "&"
	}
	return raw + sep + q.Encode()
}

func parseScopes(raw string) ([]string, error) {
	var out []string
	for _, sc := range strings.Fields(raw) {
		if !slices.Contains(MCPScopes, sc) {
			return nil, oauthErr("invalid_scope", "unknown scope "+sc)
		}
		if !slices.Contains(out, sc) {
			out = append(out, sc)
		}
	}
	return out, nil
}

func (s *Service) checkResource(raw string) bool {
	if raw == "" {
		return true // older clients do not send it (RFC 8707 is optional)
	}
	r := strings.TrimRight(raw, "/")
	return r == s.oauth.resource || r == s.oauth.issuer
}

// StartAuthorization validates an authorization request and stores it for
// the consent page. It returns the request ID. Errors about the client or
// its redirect URI are shown to the person (*OAuthError); all others go
// back to the client (*AuthorizeRedirectError).
func (s *Service) StartAuthorization(ctx context.Context, p AuthorizeParams) (string, error) {
	if !s.oauth.enabled {
		return "", ErrOAuthDisabled
	}
	client, err := s.resolveClient(ctx, p.ClientID)
	if err != nil {
		return "", err
	}
	if p.RedirectURI == "" || !redirectMatches(client.RedirectURIs, p.RedirectURI) {
		return "", oauthErr("invalid_request", "the redirect URI is not registered for this client")
	}
	fail := func(code, desc string) (string, error) {
		return "", &AuthorizeRedirectError{RedirectURI: p.RedirectURI, State: p.State, Err: &OAuthError{Code: code, Description: desc}}
	}
	if len(p.State) > maxOAuthState {
		return fail("invalid_request", "state is too long")
	}
	if p.ResponseType != "code" {
		return fail("unsupported_response_type", "only the authorization code flow is supported")
	}
	if p.CodeChallengeMethod != "S256" || len(p.CodeChallenge) < 43 || len(p.CodeChallenge) > 128 {
		return fail("invalid_request", "PKCE with code_challenge_method S256 is required")
	}
	scopes, err := parseScopes(p.Scope)
	if err != nil {
		return fail("invalid_scope", "unknown scope requested")
	}
	if !s.checkResource(p.Resource) {
		return fail("invalid_target", "unknown resource")
	}
	id := auth.NewToken("")
	now := s.now()
	err = storage.InsertOAuthRequest(ctx, s.db.W, storage.OAuthRequest{IDHash: auth.HashToken(id), ClientID: client.ID,
		RedirectURI: p.RedirectURI, State: p.State, Scopes: scopes, CodeChallenge: p.CodeChallenge, Resource: s.oauth.resource,
		CreatedAt: now, ExpiresAt: now.Add(oauthRequestTTL)})
	return id, err
}

// ConsentHousehold is a household the person can connect a client to.
type ConsentHousehold struct {
	ID, Name, Role string
	Scopes         []string // the scopes the role allows
}

// ConsentRequest is what the consent page shows.
type ConsentRequest struct {
	ClientName, ClientURI, RedirectHost string
	Metadata                            bool // client identified by a metadata URL (verified domain)
	ClientID                            string
	Scopes                              []string // requested; empty means all
	Households                          []ConsentHousehold
	ExpiresAt                           time.Time
}

// AuthorizationRequest loads a pending request for the consent page.
func (s *Service) AuthorizationRequest(ctx context.Context, userID, id string) (ConsentRequest, error) {
	var out ConsentRequest
	if !s.oauth.enabled {
		return out, ErrOAuthDisabled
	}
	r, err := storage.GetOAuthRequest(ctx, s.db.R, auth.HashToken(id), s.now())
	if err != nil {
		return out, err
	}
	c, err := storage.GetOAuthClient(ctx, s.db.R, r.ClientID)
	if err != nil {
		return out, err
	}
	u, _ := url.Parse(r.RedirectURI)
	out = ConsentRequest{ClientName: c.Name, ClientURI: c.ClientURI, ClientID: c.ID, Metadata: c.Kind == "metadata",
		RedirectHost: u.Host, Scopes: r.Scopes, ExpiresAt: r.ExpiresAt}
	hhs, err := storage.ListUserHouseholds(ctx, s.db.R, userID)
	if err != nil {
		return out, err
	}
	for _, h := range hhs {
		out.Households = append(out.Households, ConsentHousehold{ID: h.ID, Name: h.Name, Role: h.Role, Scopes: allowedScopes(h.Role)})
	}
	return out, nil
}

func allowedScopes(role string) []string {
	out := []string{}
	for _, sc := range MCPScopes {
		if jobScope(sc) && !household.Role(role).Can(household.PermManageTokens) {
			continue
		}
		out = append(out, sc)
	}
	return out
}

// ApproveAuthorization records the consent and returns the redirect to
// the client with an authorization code.
func (s *Service) ApproveAuthorization(ctx context.Context, userID, id, householdID string, scopes []string) (string, error) {
	if !s.oauth.enabled {
		return "", ErrOAuthDisabled
	}
	now := s.now()
	var redirect string
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		r, err := storage.GetOAuthRequest(ctx, tx, auth.HashToken(id), now)
		if err != nil {
			return err
		}
		m, err := s.membership(ctx, tx, householdID, userID, household.PermRead)
		if err != nil {
			return err
		}
		chosen := slices.Clone(scopes)
		slices.Sort(chosen)
		chosen = slices.Compact(chosen)
		if len(chosen) == 0 {
			return invalid("/scopes", "choose at least one permission")
		}
		// The person may grant more than the app asked for: apps remember the
		// scopes they saw when they were set up and miss newer ones. The token
		// response names the granted scopes (RFC 6749, 3.3).
		allowed := allowedScopes(m.Role)
		for _, sc := range chosen {
			if !slices.Contains(MCPScopes, sc) {
				return invalid("/scopes", "unknown permission "+sc)
			}
			if !slices.Contains(allowed, sc) {
				return ErrForbidden
			}
		}
		c, err := storage.GetOAuthClient(ctx, tx, r.ClientID)
		if err != nil {
			return err
		}
		g := storage.OAuthGrant{ID: storage.NewID(), ClientID: r.ClientID, UserID: userID, HouseholdID: householdID, Scopes: chosen,
			Resource: r.Resource, CreatedAt: now}
		if err := storage.InsertOAuthGrant(ctx, tx, g); err != nil {
			return err
		}
		code := auth.NewToken(oauthCodePrefix)
		if err := storage.InsertOAuthToken(ctx, tx, storage.OAuthToken{ID: storage.NewID(), GrantID: g.ID, Kind: "code",
			RedirectURI: r.RedirectURI, CodeChallenge: r.CodeChallenge, CreatedAt: now, ExpiresAt: now.Add(oauthCodeTTL)}, auth.HashToken(code)); err != nil {
			return err
		}
		if err := storage.DeleteOAuthRequest(ctx, tx, r.IDHash); err != nil {
			return err
		}
		q := url.Values{"code": {code}, "iss": {s.oauth.issuer}}
		if r.State != "" {
			q.Set("state", r.State)
		}
		redirect = appendQuery(r.RedirectURI, q)
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: userID, Action: "oauth.authorized",
			TargetType: "oauth_grant", TargetID: g.ID, Details: map[string]any{"client": c.Name, "scopes": chosen}, CreatedAt: now})
	})
	return redirect, err
}

// DenyAuthorization drops the request and returns the error redirect.
func (s *Service) DenyAuthorization(ctx context.Context, id string) (string, error) {
	if !s.oauth.enabled {
		return "", ErrOAuthDisabled
	}
	r, err := storage.GetOAuthRequest(ctx, s.db.R, auth.HashToken(id), s.now())
	if err != nil {
		return "", err
	}
	if err := storage.DeleteOAuthRequest(ctx, s.db.W, r.IDHash); err != nil {
		return "", err
	}
	e := &AuthorizeRedirectError{RedirectURI: r.RedirectURI, State: r.State,
		Err: &OAuthError{Code: "access_denied", Description: "the person declined the request"}}
	return e.RedirectURL(s.oauth.issuer), nil
}

// TokenResponse is the answer of the token endpoint.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

func pkceMatches(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	return auth.Equal(base64.RawURLEncoding.EncodeToString(sum[:]), challenge)
}

// activeGrant loads a grant that is not revoked, whose person is still a
// member of the household and whose account is not disabled.
func activeGrant(ctx context.Context, q storage.Querier, id string) (storage.OAuthGrant, error) {
	g, err := storage.GetOAuthGrant(ctx, q, id)
	if err != nil {
		return g, err
	}
	if g.RevokedAt != nil {
		return g, storage.ErrNotFound
	}
	if u, err := storage.GetUser(ctx, q, g.UserID); err != nil || u.Disabled {
		return g, storage.ErrNotFound
	}
	if _, err := storage.GetMembership(ctx, q, g.HouseholdID, g.UserID); err != nil {
		return g, err
	}
	return g, nil
}

func (s *Service) issueTokens(ctx context.Context, tx *sql.Tx, g storage.OAuthGrant, now time.Time) (TokenResponse, error) {
	access, refresh := auth.NewToken(OAuthAccessPrefix), auth.NewToken(OAuthRefreshPrefix)
	if err := storage.InsertOAuthToken(ctx, tx, storage.OAuthToken{ID: storage.NewID(), GrantID: g.ID, Kind: "access", CreatedAt: now,
		ExpiresAt: now.Add(OAuthAccessTTL)}, auth.HashToken(access)); err != nil {
		return TokenResponse{}, err
	}
	if err := storage.InsertOAuthToken(ctx, tx, storage.OAuthToken{ID: storage.NewID(), GrantID: g.ID, Kind: "refresh", CreatedAt: now,
		ExpiresAt: now.Add(OAuthRefreshTTL)}, auth.HashToken(refresh)); err != nil {
		return TokenResponse{}, err
	}
	if err := storage.TouchOAuthClient(ctx, tx, g.ClientID, now); err != nil {
		return TokenResponse{}, err
	}
	return TokenResponse{AccessToken: access, TokenType: "Bearer", ExpiresIn: int(OAuthAccessTTL / time.Second), RefreshToken: refresh,
		Scope: strings.Join(g.Scopes, " ")}, nil
}

var errInvalidGrant = oauthErr("invalid_grant", "the code or refresh token is invalid, expired or was already used")

// revokeOnReplay revokes a grant whose single-use code or refresh token
// was presented again: someone else may hold a copy (RFC 9700).
func (s *Service) revokeOnReplay(ctx context.Context, g storage.OAuthGrant, kind string) {
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := storage.RevokeOAuthGrant(ctx, tx, g.ID, now); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: g.HouseholdID, ActorUserID: g.UserID, Action: "oauth.replay_revoked",
			TargetType: "oauth_grant", TargetID: g.ID, Result: "failure", Details: map[string]any{"client": g.ClientName, "kind": kind}, CreatedAt: now})
	})
	if err != nil {
		s.log.ErrorContext(ctx, "revoke replayed oauth grant", "error", err.Error())
	}
}

// ExchangeCode redeems an authorization code (with PKCE) for tokens.
func (s *Service) ExchangeCode(ctx context.Context, clientID, code, redirectURI, verifier, resource string) (TokenResponse, error) {
	if !s.oauth.enabled {
		return TokenResponse{}, ErrOAuthDisabled
	}
	if !strings.HasPrefix(code, oauthCodePrefix) || len(code) > 128 {
		return TokenResponse{}, errInvalidGrant
	}
	if !s.checkResource(resource) {
		return TokenResponse{}, oauthErr("invalid_target", "unknown resource")
	}
	now := s.now()
	var out TokenResponse
	var replayed *storage.OAuthGrant
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		t, err := storage.GetOAuthTokenByHash(ctx, tx, "code", auth.HashToken(code))
		if errors.Is(err, storage.ErrNotFound) {
			return errInvalidGrant
		}
		if err != nil {
			return err
		}
		g, err := storage.GetOAuthGrant(ctx, tx, t.GrantID)
		if err != nil {
			return errInvalidGrant
		}
		if g.ClientID != clientID {
			return errInvalidGrant
		}
		if t.UsedAt != nil {
			replayed = &g
			return errInvalidGrant
		}
		if t.RevokedAt != nil || !now.Before(t.ExpiresAt) || t.RedirectURI != redirectURI || !pkceMatches(verifier, t.CodeChallenge) {
			return errInvalidGrant
		}
		if ok, err := storage.UseOAuthToken(ctx, tx, t.ID, now); err != nil || !ok {
			if err == nil {
				err = errInvalidGrant
			}
			return err
		}
		if g, err = activeGrant(ctx, tx, g.ID); err != nil {
			return errInvalidGrant
		}
		out, err = s.issueTokens(ctx, tx, g, now)
		return err
	})
	if replayed != nil {
		s.revokeOnReplay(ctx, *replayed, "code")
	}
	return out, err
}

// RefreshTokens rotates a refresh token. A reused refresh token revokes
// the whole grant.
func (s *Service) RefreshTokens(ctx context.Context, clientID, refresh, resource string) (TokenResponse, error) {
	if !s.oauth.enabled {
		return TokenResponse{}, ErrOAuthDisabled
	}
	if !strings.HasPrefix(refresh, OAuthRefreshPrefix) || len(refresh) > 128 {
		return TokenResponse{}, errInvalidGrant
	}
	if !s.checkResource(resource) {
		return TokenResponse{}, oauthErr("invalid_target", "unknown resource")
	}
	now := s.now()
	var out TokenResponse
	var replayed *storage.OAuthGrant
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		t, err := storage.GetOAuthTokenByHash(ctx, tx, "refresh", auth.HashToken(refresh))
		if errors.Is(err, storage.ErrNotFound) {
			return errInvalidGrant
		}
		if err != nil {
			return err
		}
		g, err := storage.GetOAuthGrant(ctx, tx, t.GrantID)
		if err != nil || g.ClientID != clientID {
			return errInvalidGrant
		}
		if t.UsedAt != nil && g.RevokedAt == nil {
			replayed = &g
			return errInvalidGrant
		}
		if t.UsedAt != nil || t.RevokedAt != nil || !now.Before(t.ExpiresAt) {
			return errInvalidGrant
		}
		if ok, err := storage.UseOAuthToken(ctx, tx, t.ID, now); err != nil || !ok {
			if err == nil {
				err = errInvalidGrant
			}
			return err
		}
		if g, err = activeGrant(ctx, tx, g.ID); err != nil {
			return errInvalidGrant
		}
		out, err = s.issueTokens(ctx, tx, g, now)
		return err
	})
	if replayed != nil {
		s.revokeOnReplay(ctx, *replayed, "refresh")
	}
	return out, err
}

// RevokeOAuthToken revokes an access or refresh token (RFC 7009). A
// refresh token ends the whole grant. Unknown tokens are ignored.
func (s *Service) RevokeOAuthToken(ctx context.Context, clientID, token string) error {
	if !s.oauth.enabled {
		return ErrOAuthDisabled
	}
	var kind string
	switch {
	case strings.HasPrefix(token, OAuthAccessPrefix):
		kind = "access"
	case strings.HasPrefix(token, OAuthRefreshPrefix):
		kind = "refresh"
	default:
		return nil
	}
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		t, err := storage.GetOAuthTokenByHash(ctx, tx, kind, auth.HashToken(token))
		if errors.Is(err, storage.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		g, err := storage.GetOAuthGrant(ctx, tx, t.GrantID)
		if errors.Is(err, storage.ErrNotFound) || (err == nil && g.ClientID != clientID) {
			return nil // not this client's token: nothing to say about it
		}
		if err != nil {
			return err
		}
		if kind == "access" {
			return storage.RevokeOAuthTokenByID(ctx, tx, t.ID, now)
		}
		if err := storage.RevokeOAuthGrant(ctx, tx, g.ID, now); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: g.HouseholdID, ActorUserID: g.UserID, Action: "oauth.revoked",
			TargetType: "oauth_grant", TargetID: g.ID, Details: map[string]any{"client": g.ClientName, "by": "client"}, CreatedAt: now})
	})
}

// AuthenticateOAuth resolves an access token into a delegated token: it
// acts for the person, in the grant's household, with the grant's scopes.
func (s *Service) AuthenticateOAuth(ctx context.Context, token string) (storage.ServiceToken, error) {
	if !s.oauth.enabled || !strings.HasPrefix(token, OAuthAccessPrefix) || len(token) > 128 {
		return storage.ServiceToken{}, ErrInvalidToken
	}
	now := s.now()
	t, err := storage.GetOAuthTokenByHash(ctx, s.db.R, "access", auth.HashToken(token))
	if errors.Is(err, storage.ErrNotFound) {
		return storage.ServiceToken{}, ErrInvalidToken
	}
	if err != nil {
		return storage.ServiceToken{}, err
	}
	if t.RevokedAt != nil || !now.Before(t.ExpiresAt) {
		return storage.ServiceToken{}, ErrInvalidToken
	}
	g, err := activeGrant(ctx, s.db.R, t.GrantID)
	if errors.Is(err, storage.ErrNotFound) {
		return storage.ServiceToken{}, ErrInvalidToken
	}
	if err != nil {
		return storage.ServiceToken{}, err
	}
	if g.LastUsedAt == nil || now.Sub(*g.LastUsedAt) >= time.Minute {
		if err := storage.TouchOAuthGrant(ctx, s.db.W, g.ID, now); err != nil {
			s.log.WarnContext(ctx, "touch oauth grant", "error", err.Error())
		}
	}
	return storage.ServiceToken{ID: t.ID, ExpiresAt: t.ExpiresAt, OnBehalfOf: g.UserID,
		Account: storage.ServiceAccount{ID: g.ID, HouseholdID: g.HouseholdID, Name: g.ClientName, Scopes: g.Scopes, CreatedBy: g.UserID,
			CreatedAt: g.CreatedAt, UpdatedAt: g.CreatedAt}}, nil
}

// MyOAuthGrants lists the person's connected apps.
func (s *Service) MyOAuthGrants(ctx context.Context, userID string) ([]storage.OAuthGrant, error) {
	return storage.ListUserGrants(ctx, s.db.R, userID)
}

// HouseholdOAuthGrants lists the connected apps of a household (owners
// and admins).
func (s *Service) HouseholdOAuthGrants(ctx context.Context, userID, householdID string) ([]storage.OAuthGrant, error) {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermManageTokens); err != nil {
		return nil, err
	}
	return storage.ListHouseholdGrants(ctx, s.db.R, householdID)
}

// RevokeOAuthGrant disconnects an app: the person's own, or any of the
// household for owners and admins (householdID set).
func (s *Service) RevokeOAuthGrant(ctx context.Context, userID, householdID, id string) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		g, err := storage.GetOAuthGrant(ctx, tx, id)
		if err != nil || g.RevokedAt != nil {
			return ErrNotFound
		}
		if householdID == "" {
			if g.UserID != userID {
				return ErrNotFound
			}
		} else {
			if g.HouseholdID != householdID {
				return ErrNotFound
			}
			if _, err := s.membership(ctx, tx, householdID, userID, household.PermManageTokens); err != nil {
				return err
			}
		}
		if err := storage.RevokeOAuthGrant(ctx, tx, id, now); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: g.HouseholdID, ActorUserID: userID, Action: "oauth.revoked",
			TargetType: "oauth_grant", TargetID: id, Details: map[string]any{"client": g.ClientName}, CreatedAt: now})
	})
}

// sweepOAuth removes expired OAuth data.
func (s *Service) sweepOAuth(ctx context.Context, now time.Time) error {
	return storage.SweepOAuth(ctx, s.db.W, now, oauthRetention, oauthClientGrace)
}
