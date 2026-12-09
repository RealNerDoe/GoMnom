// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"strings"

	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func toUser(u storage.User) User {
	tabs := u.NavTabs
	if tabs == nil {
		tabs = service.NavTabs
	}
	nav := make([]NavTab, len(tabs))
	for i, t := range tabs {
		nav[i] = NavTab(t)
	}
	return User{Id: u.ID, Email: u.Email, DisplayName: u.DisplayName, Locale: Locale(u.Locale), NavTabs: nav}
}

func toSummaries(hs []storage.HouseholdSummary) []HouseholdSummary {
	out := make([]HouseholdSummary, 0, len(hs))
	for _, h := range hs {
		out = append(out, HouseholdSummary{Id: h.ID, Name: h.Name, Role: Role(h.Role)})
	}
	return out
}

func (s *apiServer) me(ctx context.Context, userID, csrf string) (Me, error) {
	u, hs, err := s.deps.Service.Me(ctx, userID)
	if err != nil {
		return Me{}, err
	}
	totp, err := s.deps.Service.TOTPEnabled(ctx, userID)
	if err != nil {
		return Me{}, err
	}
	setup, err := s.deps.Service.SecondFactorSetupRequired(ctx, userID)
	if err != nil {
		return Me{}, err
	}
	return Me{User: toUser(u), Households: toSummaries(hs), CsrfToken: csrf, TotpEnabled: totp, SecondFactorSetupRequired: setup}, nil
}

func (s *apiServer) PasswordLogin(ctx context.Context, req PasswordLoginRequestObject) (PasswordLoginResponseObject, error) {
	w, r := httpFrom(ctx)
	if req.Body == nil {
		return nil, service.ErrInvalidCredentials
	}
	if ok, wait := s.deps.LoginIPLimiter.Allow(ClientIPFrom(ctx).String()); !ok {
		return nil, rateLimitedError{wait}
	}
	// Every attempt counts before the password is checked, so concurrent
	// requests cannot all pass the limit; success resets it.
	account := strings.ToLower(strings.TrimSpace(req.Body.Email))
	if ok, wait := s.deps.LoginAccountLimiter.Allow(account); !ok {
		return nil, rateLimitedError{wait}
	}
	ns, err := s.deps.Service.PasswordLogin(ctx, req.Body.Email, req.Body.Password, r.UserAgent())
	if err != nil {
		// A second factor still missing keeps the count: it is reset only
		// when the whole sign-in succeeded.
		return nil, err
	}
	s.deps.LoginAccountLimiter.Reset(account)
	setSessionCookie(w, r, ns.Token, ns.Session.AbsoluteExpiresAt)
	me, err := s.me(ctx, ns.User.ID, ns.Session.CSRFToken)
	if err != nil {
		return nil, err
	}
	return PasswordLogin200JSONResponse(me), nil
}

func (s *apiServer) Logout(ctx context.Context, _ LogoutRequestObject) (LogoutResponseObject, error) {
	w, r := httpFrom(ctx)
	if p, ok := PrincipalFrom(ctx); ok {
		if err := s.deps.Service.Logout(ctx, p.User.ID, p.Session.ID); err != nil {
			return nil, err
		}
	}
	clearSessionCookies(w, r)
	// Removes the service worker caches and local storage of this origin.
	w.Header().Set("Clear-Site-Data", `"cache", "storage"`)
	return Logout204Response{}, nil
}

func (s *apiServer) GetMe(ctx context.Context, _ GetMeRequestObject) (GetMeResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	me, err := s.me(ctx, p.User.ID, p.Session.CSRFToken)
	if err != nil {
		return nil, err
	}
	return GetMe200JSONResponse(me), nil
}

func (s *apiServer) UpdateMe(ctx context.Context, req UpdateMeRequestObject) (UpdateMeResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	var locale *string
	if req.Body.Locale != nil {
		l := string(*req.Body.Locale)
		locale = &l
	}
	var navTabs *[]string
	if req.Body.NavTabs != nil {
		tabs := make([]string, len(*req.Body.NavTabs))
		for i, t := range *req.Body.NavTabs {
			tabs[i] = string(t)
		}
		navTabs = &tabs
	}
	if _, err := s.deps.Service.UpdateMe(ctx, p.User.ID, req.Body.DisplayName, locale, navTabs); err != nil {
		return nil, err
	}
	me, err := s.me(ctx, p.User.ID, p.Session.CSRFToken)
	if err != nil {
		return nil, err
	}
	return UpdateMe200JSONResponse(me), nil
}

func (s *apiServer) ChangePassword(ctx context.Context, req ChangePasswordRequestObject) (ChangePasswordResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	current := ""
	if req.Body.CurrentPassword != nil {
		current = *req.Body.CurrentPassword
	}
	if err := s.deps.Service.ChangePassword(ctx, p.User.ID, p.Session, current, req.Body.NewPassword); err != nil {
		return nil, err
	}
	return ChangePassword204Response{}, nil
}

func (s *apiServer) ListMySessions(ctx context.Context, _ ListMySessionsRequestObject) (ListMySessionsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	sessions, err := s.deps.Service.Sessions(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	out := SessionList{Items: make([]SessionInfo, 0, len(sessions))}
	for _, ss := range sessions {
		out.Items = append(out.Items, SessionInfo{
			Id: ss.ID, Method: SessionInfoMethod(ss.Method), UserAgent: ss.UserAgent,
			CreatedAt: ss.CreatedAt, LastSeenAt: ss.LastSeenAt, ExpiresAt: ss.ExpiresAt,
			Current: ss.ID == p.Session.ID,
		})
	}
	return ListMySessions200JSONResponse(out), nil
}

func (s *apiServer) RevokeMySession(ctx context.Context, req RevokeMySessionRequestObject) (RevokeMySessionResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.RevokeSession(ctx, p.User.ID, req.SessionId); err != nil {
		return nil, err
	}
	if req.SessionId == p.Session.ID {
		w, r := httpFrom(ctx)
		clearSessionCookies(w, r)
	}
	return RevokeMySession204Response{}, nil
}
