// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/RealNerDoe/GoMnom/internal/service"
)

// Two-factor authentication (ADR 0016).

func toChallenge(c *service.SecondFactorChallenge) *SecondFactorChallenge {
	factors := make([]SecondFactorChallengeFactors, 0, len(c.Factors))
	for _, f := range c.Factors {
		factors = append(factors, SecondFactorChallengeFactors(f))
	}
	return &SecondFactorChallenge{Token: c.Token, Factors: factors, ExpiresAt: c.ExpiresAt}
}

func (s *apiServer) BeginSecondFactorPasskey(ctx context.Context, req BeginSecondFactorPasskeyRequestObject) (BeginSecondFactorPasskeyResponseObject, error) {
	_, r := httpFrom(ctx)
	rp, err := s.relyingParty(r)
	if err != nil {
		return nil, err
	}
	if ok, wait := s.deps.LoginIPLimiter.Peek(ClientIPFrom(ctx).String()); !ok {
		return nil, rateLimitedError{wait}
	}
	c, err := s.deps.Service.BeginSecondFactorPasskey(ctx, rp, req.Body.Token)
	if err != nil {
		return nil, err
	}
	return BeginSecondFactorPasskey200JSONResponse(toCeremony(c)), nil
}

func (s *apiServer) SecondFactorLogin(ctx context.Context, req SecondFactorLoginRequestObject) (SecondFactorLoginResponseObject, error) {
	w, r := httpFrom(ctx)
	ip := ClientIPFrom(ctx).String()
	if ok, wait := s.deps.LoginIPLimiter.Peek(ip); !ok {
		return nil, rateLimitedError{wait}
	}
	// Failures count against the account like wrong passwords, so new
	// pending sign-ins do not give an attacker who knows the password
	// fresh attempts at the code.
	email, _ := s.deps.Service.PendingLoginEmail(ctx, req.Body.Token)
	account := strings.ToLower(email)
	if account != "" {
		if ok, wait := s.deps.LoginAccountLimiter.Peek(account); !ok {
			return nil, rateLimitedError{wait}
		}
	}
	in := service.SecondFactorInput{Token: req.Body.Token, Method: string(req.Body.Method)}
	if req.Body.Code != nil {
		in.Code = *req.Body.Code
	}
	if req.Body.CeremonyId != nil {
		in.CeremonyID = *req.Body.CeremonyId
	}
	var rp service.RelyingParty
	if in.Method == service.FactorPasskey {
		var err error
		if rp, err = s.relyingParty(r); err != nil {
			return nil, err
		}
		if req.Body.Credential != nil {
			if in.Credential, err = json.Marshal(*req.Body.Credential); err != nil {
				return nil, service.ErrSecondFactorFailed
			}
		}
	}
	ns, err := s.deps.Service.FinishSecondFactor(ctx, rp, in)
	if err != nil {
		if errors.Is(err, service.ErrSecondFactorFailed) || errors.Is(err, service.ErrSecondFactorExpired) {
			s.deps.LoginIPLimiter.Allow(ip)
			if account != "" {
				s.deps.LoginAccountLimiter.Allow(account)
			}
		}
		return nil, err
	}
	if account != "" {
		s.deps.LoginAccountLimiter.Reset(account)
	}
	setSessionCookie(w, r, ns.Token, ns.Session.AbsoluteExpiresAt)
	me, err := s.me(ctx, ns.User.ID, ns.Session.CSRFToken)
	if err != nil {
		return nil, err
	}
	return SecondFactorLogin200JSONResponse(me), nil
}

func (s *apiServer) GetTOTPStatus(ctx context.Context, _ GetTOTPStatusRequestObject) (GetTOTPStatusResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	st, err := s.deps.Service.GetTOTPStatus(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	return GetTOTPStatus200JSONResponse(TOTPStatus{Enabled: st.Enabled, ConfirmedAt: st.ConfirmedAt, Required: st.Required}), nil
}

func (s *apiServer) BeginTOTPSetup(ctx context.Context, _ BeginTOTPSetupRequestObject) (BeginTOTPSetupResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	setup, err := s.deps.Service.BeginTOTPSetup(ctx, p.Session)
	if err != nil {
		return nil, err
	}
	w, _ := httpFrom(ctx)
	w.Header().Set("Cache-Control", "no-store")
	return BeginTOTPSetup201JSONResponse(TOTPSetup{Secret: setup.Secret, Uri: setup.URI, QrCodeSvg: setup.QRCode}), nil
}

func (s *apiServer) ConfirmTOTP(ctx context.Context, req ConfirmTOTPRequestObject) (ConfirmTOTPResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	account := "totp:" + p.User.ID
	if ok, wait := s.deps.LoginAccountLimiter.Peek(account); !ok {
		return nil, rateLimitedError{wait}
	}
	codes, err := s.deps.Service.ConfirmTOTP(ctx, p.Session, req.Body.Code)
	if err != nil {
		var v *service.ValidationError
		if errors.As(err, &v) {
			s.deps.LoginAccountLimiter.Allow(account)
		}
		return nil, err
	}
	s.deps.LoginAccountLimiter.Reset(account)
	out := TOTPConfirmed{}
	if len(codes) > 0 {
		out.RecoveryCodes = &codes
		w, _ := httpFrom(ctx)
		w.Header().Set("Cache-Control", "no-store")
	}
	return ConfirmTOTP200JSONResponse(out), nil
}

func (s *apiServer) RemoveTOTP(ctx context.Context, _ RemoveTOTPRequestObject) (RemoveTOTPResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.RemoveTOTP(ctx, p.Session); err != nil {
		return nil, err
	}
	return RemoveTOTP204Response{}, nil
}

// setupOnlyPaths are what an account may still do while the instance
// requires a second factor it has not set up: read its own account, set
// up TOTP, confirm the sign-in for that, and sign out.
var setupOnlyPaths = map[string]bool{
	"POST " + APIBasePath + "/me/totp":             true,
	"POST " + APIBasePath + "/me/totp/confirm":     true,
	"POST " + APIBasePath + "/auth/reauthenticate": true,
	"POST " + APIBasePath + "/auth/logout":         true,
}

func allowedDuringSetup(r *http.Request) bool {
	path := r.URL.Path
	if r.Method == http.MethodGet && (path == APIBasePath+"/me" || strings.HasPrefix(path, APIBasePath+"/me/")) {
		return true
	}
	return setupOnlyPaths[r.Method+" "+path]
}

// withSecondFactorRequirement enforces GOMNOM_REQUIRE_2FA on every
// request, so it also applies to sessions that started before it was
// switched on or before someone became owner or admin.
func withSecondFactorRequirement(svc *service.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalFrom(r.Context())
			if !ok || svc.RequireTwoFactorMode() == service.Require2FAOff || allowedDuringSetup(r) {
				next.ServeHTTP(w, r)
				return
			}
			required, err := svc.SecondFactorSetupRequired(r.Context(), p.User.ID)
			if err != nil {
				writeProblem(w, r, http.StatusServiceUnavailable, ProblemUnavailable, "")
				return
			}
			if required {
				writeProblem(w, r, http.StatusForbidden, ProblemSecondFactorSetupRequired,
					"This instance requires a second factor. Set up an authenticator app under Account → Security.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
