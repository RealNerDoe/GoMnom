// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/service"
)

// The state cookie binds an authorization request to the browser that
// started it, so a callback URL injected into another browser fails
// (login CSRF). SameSite=Lax lets it through the top-level redirect back.
const (
	oidcStateCookie = "gomnom_oidc_state"
	oidcCookiePath  = APIBasePath + "/auth/oidc/"
	oidcCookieAge   = 600
)

func (s *apiServer) oidcRedirectURL(r *http.Request) string {
	return s.publicOrigin(r) + APIBasePath + "/auth/oidc/callback"
}

func setOIDCStateCookie(w http.ResponseWriter, r *http.Request, state string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: oidcStateCookie, Value: state, Path: oidcCookiePath, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: secureContext(r), MaxAge: maxAge})
}

// safeLocalPath accepts only same-site paths as redirect targets. Control
// characters and backslashes are refused outright: browsers drop tabs and
// newlines while parsing, so "/\t/evil" would become "//evil".
func safeLocalPath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' }) {
		return "/"
	}
	if u, err := url.Parse(p); err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return p
}

func (s *apiServer) GetAuthMethods(context.Context, GetAuthMethodsRequestObject) (GetAuthMethodsResponseObject, error) {
	out := GetAuthMethods200JSONResponse{Password: true, Signup: s.deps.Service.SignupEnabled()}
	if name := s.deps.Service.OIDCDisplayName(); name != "" {
		out.Oidc = &struct {
			Name string `json:"name"`
		}{Name: name}
	}
	return out, nil
}

func (s *apiServer) StartOIDCLogin(ctx context.Context, req StartOIDCLoginRequestObject) (StartOIDCLoginResponseObject, error) {
	w, r := httpFrom(ctx)
	if ok, wait := s.deps.LoginIPLimiter.Peek(ClientIPFrom(ctx).String()); !ok {
		return nil, rateLimitedError{wait}
	}
	next := "/"
	if req.Body != nil && req.Body.Next != nil {
		next = safeLocalPath(*req.Body.Next)
	}
	url, state, err := s.deps.Service.StartOIDC(ctx, "login", "", next, s.oidcRedirectURL(r))
	if err != nil {
		return nil, err
	}
	setOIDCStateCookie(w, r, state, oidcCookieAge)
	return StartOIDCLogin200JSONResponse{Url: url}, nil
}

func (s *apiServer) StartIdentityLink(ctx context.Context, _ StartIdentityLinkRequestObject) (StartIdentityLinkResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.RequireRecentAuth(p.Session); err != nil {
		return nil, err
	}
	w, r := httpFrom(ctx)
	url, state, err := s.deps.Service.StartOIDC(ctx, "link", p.User.ID, "/account", s.oidcRedirectURL(r))
	if err != nil {
		return nil, err
	}
	setOIDCStateCookie(w, r, state, oidcCookieAge)
	return StartIdentityLink200JSONResponse{Url: url}, nil
}

func oidcReason(err error) string {
	switch {
	case errors.Is(err, service.ErrOIDCUnlinked):
		return "unlinked"
	case errors.Is(err, service.ErrOIDCAlreadyLinked):
		return "taken"
	case errors.Is(err, service.ErrOIDCUnavailable), errors.Is(err, service.ErrOIDCDisabled):
		return "unavailable"
	default:
		return "failed"
	}
}

// OidcCallback never answers with an error page: it always sends the
// browser back into the PWA, which explains the outcome.
func (s *apiServer) OidcCallback(ctx context.Context, req OidcCallbackRequestObject) (OidcCallbackResponseObject, error) {
	w, r := httpFrom(ctx)
	redirect := func(to string) (OidcCallbackResponseObject, error) {
		return OidcCallback302Response{Headers: OidcCallback302ResponseHeaders{Location: &to}}, nil
	}
	cookie, _ := r.Cookie(oidcStateCookie)
	setOIDCStateCookie(w, r, "", -1)

	state, code := deref(req.Params.State), deref(req.Params.Code)
	if cookie == nil || state == "" || !auth.Equal(cookie.Value, state) {
		s.deps.LoginIPLimiter.Allow(ClientIPFrom(ctx).String())
		return redirect("/login?oidc=failed")
	}
	if req.Params.Error != nil || code == "" {
		// The user canceled at the provider; consume the state anyway.
		if s.deps.Service.AbandonOIDC(ctx, state) == "link" {
			return redirect("/account?oidc=failed")
		}
		return redirect("/login?oidc=failed")
	}
	res, err := s.deps.Service.FinishOIDC(ctx, state, code, s.oidcRedirectURL(r), r.UserAgent())
	if res.Mode == "link" {
		if err != nil {
			return redirect("/account?oidc=" + oidcReason(err))
		}
		return redirect("/account?oidc=linked")
	}
	if err != nil {
		s.deps.LoginIPLimiter.Allow(ClientIPFrom(ctx).String())
		return redirect("/login?oidc=" + oidcReason(err))
	}
	setSessionCookie(w, r, res.Session.Token, res.Session.Session.AbsoluteExpiresAt)
	return redirect(safeLocalPath(res.Next))
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *apiServer) ListIdentities(ctx context.Context, _ ListIdentitiesRequestObject) (ListIdentitiesResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.deps.Service.OIDCIdentities(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	name := s.deps.Service.OIDCDisplayName()
	out := IdentityList{Items: make([]Identity, 0, len(list)), Available: name != ""}
	for _, i := range list {
		id := Identity{Id: i.ID, Provider: name, CreatedAt: i.CreatedAt, LastUsedAt: i.LastUsedAt}
		if id.Provider == "" {
			id.Provider = i.Issuer
		}
		if i.Email != "" {
			id.Email = &i.Email
		}
		out.Items = append(out.Items, id)
	}
	return ListIdentities200JSONResponse(out), nil
}

func (s *apiServer) UnlinkIdentity(ctx context.Context, req UnlinkIdentityRequestObject) (UnlinkIdentityResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.UnlinkOIDCIdentity(ctx, p.Session, req.IdentityId); err != nil {
		return nil, err
	}
	return UnlinkIdentity204Response{}, nil
}
