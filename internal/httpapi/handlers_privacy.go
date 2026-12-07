// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"

	"github.com/RealNerDoe/GoMnom/internal/service"
)

func (s *apiServer) Signup(ctx context.Context, req SignupRequestObject) (SignupResponseObject, error) {
	if !s.deps.Service.SignupEnabled() {
		return nil, service.ErrSignupDisabled
	}
	if ok, wait := s.deps.LoginIPLimiter.Allow(ClientIPFrom(ctx).String()); !ok {
		return nil, rateLimitedError{wait}
	}
	w, r := httpFrom(ctx)
	locale := "en"
	if req.Body.Locale != nil {
		locale = string(*req.Body.Locale)
	}
	ns, err := s.deps.Service.Signup(ctx, service.SignupInput{Email: req.Body.Email, DisplayName: req.Body.DisplayName, Password: req.Body.Password,
		Locale: locale, HouseholdName: req.Body.HouseholdName, Timezone: req.Body.Timezone, UserAgent: r.UserAgent()})
	if err != nil {
		return nil, err
	}
	setSessionCookie(w, r, ns.Token, ns.Session.AbsoluteExpiresAt)
	me, err := s.me(ctx, ns.User.ID, ns.Session.CSRFToken)
	if err != nil {
		return nil, err
	}
	return Signup201JSONResponse(me), nil
}

func attachment(name string) *string {
	v := `attachment; filename="` + name + `"`
	return &v
}

func (s *apiServer) ExportMe(ctx context.Context, _ ExportMeRequestObject) (ExportMeResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	data, err := s.deps.Service.ExportMe(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	return ExportMe200JSONResponse{Body: data, Headers: ExportMe200ResponseHeaders{ContentDisposition: attachment(s.deps.Service.ExportFileName("account"))}}, nil
}

func (s *apiServer) ExportHousehold(ctx context.Context, req ExportHouseholdRequestObject) (ExportHouseholdResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	data, err := s.deps.Service.ExportHousehold(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	return ExportHousehold200JSONResponse{Body: data,
		Headers: ExportHousehold200ResponseHeaders{ContentDisposition: attachment(s.deps.Service.ExportFileName("household"))}}, nil
}

func (s *apiServer) DeleteMe(ctx context.Context, _ DeleteMeRequestObject) (DeleteMeResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.DeleteAccount(ctx, p.Session); err != nil {
		return nil, err
	}
	w, r := httpFrom(ctx)
	clearSessionCookies(w, r)
	w.Header().Set("Clear-Site-Data", `"cache", "storage"`)
	return DeleteMe204Response{}, nil
}
