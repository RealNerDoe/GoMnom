// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/RealNerDoe/GoMnom/internal/service"
)

// errPasskeysNeedHTTPS: browsers offer WebAuthn only in secure contexts and
// only for host names (a relying party ID cannot be an IP address).
var errPasskeysNeedHTTPS = errors.New("passkeys need HTTPS and a host name")

// relyingParty derives the WebAuthn relying party. A configured public URL
// wins; otherwise the request's host is used (the browser binds every
// response to the real origin, so a forged Host header cannot help).
func (s *apiServer) relyingParty(r *http.Request) (service.RelyingParty, error) {
	if u := s.deps.Config.PublicBaseURL; u != nil {
		if net.ParseIP(u.Hostname()) != nil {
			return service.RelyingParty{}, errPasskeysNeedHTTPS
		}
		return service.RelyingParty{ID: u.Hostname(), Origin: u.Scheme + "://" + u.Host}, nil
	}
	if !secureContext(r) {
		return service.RelyingParty{}, errPasskeysNeedHTTPS
	}
	scheme := "http"
	if IsSecure(r.Context()) {
		scheme = "https"
	}
	host := r.Host
	id := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		id = h
	}
	id = strings.Trim(id, "[]")
	if net.ParseIP(id) != nil {
		return service.RelyingParty{}, errPasskeysNeedHTTPS
	}
	return service.RelyingParty{ID: id, Origin: scheme + "://" + host}, nil
}

func toCeremony(c service.Ceremony) WebAuthnCeremony {
	var opts map[string]any
	_ = json.Unmarshal(c.Options, &opts)
	return WebAuthnCeremony{CeremonyId: c.ID, Options: opts}
}

func (s *apiServer) BeginPasskeyLogin(ctx context.Context, _ BeginPasskeyLoginRequestObject) (BeginPasskeyLoginResponseObject, error) {
	_, r := httpFrom(ctx)
	rp, err := s.relyingParty(r)
	if err != nil {
		return nil, err
	}
	if ok, wait := s.deps.LoginIPLimiter.Peek(ClientIPFrom(ctx).String()); !ok {
		return nil, rateLimitedError{wait}
	}
	c, err := s.deps.Service.BeginPasskeyLogin(ctx, rp)
	if err != nil {
		return nil, err
	}
	return BeginPasskeyLogin200JSONResponse(toCeremony(c)), nil
}

func (s *apiServer) PasskeyLogin(ctx context.Context, req PasskeyLoginRequestObject) (PasskeyLoginResponseObject, error) {
	w, r := httpFrom(ctx)
	rp, err := s.relyingParty(r)
	if err != nil {
		return nil, err
	}
	ip := ClientIPFrom(ctx).String()
	if ok, wait := s.deps.LoginIPLimiter.Peek(ip); !ok {
		return nil, rateLimitedError{wait}
	}
	cred, err := json.Marshal(req.Body.Credential)
	if err != nil {
		return nil, service.ErrPasskeyFailed
	}
	ns, err := s.deps.Service.FinishPasskeyLogin(ctx, rp, req.Body.CeremonyId, cred, r.UserAgent())
	if err != nil {
		if errors.Is(err, service.ErrPasskeyFailed) {
			s.deps.LoginIPLimiter.Allow(ip)
		}
		return nil, err
	}
	setSessionCookie(w, r, ns.Token, ns.Session.AbsoluteExpiresAt)
	me, err := s.me(ctx, ns.User.ID, ns.Session.CSRFToken)
	if err != nil {
		return nil, err
	}
	return PasskeyLogin200JSONResponse(me), nil
}

func (s *apiServer) RecoveryLogin(ctx context.Context, req RecoveryLoginRequestObject) (RecoveryLoginResponseObject, error) {
	w, r := httpFrom(ctx)
	if ok, wait := s.deps.LoginIPLimiter.Allow(ClientIPFrom(ctx).String()); !ok {
		return nil, rateLimitedError{wait}
	}
	account := strings.ToLower(strings.TrimSpace(req.Body.Email))
	if ok, wait := s.deps.LoginAccountLimiter.Peek(account); !ok {
		return nil, rateLimitedError{wait}
	}
	ns, err := s.deps.Service.RecoveryLogin(ctx, req.Body.Email, req.Body.Code, r.UserAgent())
	if err != nil {
		if errors.Is(err, service.ErrInvalidCredentials) {
			s.deps.LoginAccountLimiter.Allow(account)
		}
		return nil, err
	}
	s.deps.LoginAccountLimiter.Reset(account)
	setSessionCookie(w, r, ns.Token, ns.Session.AbsoluteExpiresAt)
	me, err := s.me(ctx, ns.User.ID, ns.Session.CSRFToken)
	if err != nil {
		return nil, err
	}
	return RecoveryLogin200JSONResponse(me), nil
}

func (s *apiServer) Reauthenticate(ctx context.Context, req ReauthenticateRequestObject) (ReauthenticateResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	account := "reauth:" + p.User.ID
	if ok, wait := s.deps.LoginAccountLimiter.Peek(account); !ok {
		return nil, rateLimitedError{wait}
	}
	code := ""
	if req.Body.Code != nil {
		code = *req.Body.Code
	}
	if err := s.deps.Service.Reauthenticate(ctx, p.User.ID, p.Session.ID, req.Body.Password, code); err != nil {
		var v *service.ValidationError
		if errors.As(err, &v) {
			s.deps.LoginAccountLimiter.Allow(account)
		}
		return nil, err
	}
	s.deps.LoginAccountLimiter.Reset(account)
	return Reauthenticate204Response{}, nil
}

func toAPIPasskey(p service.Passkey) Passkey {
	return Passkey{Id: p.ID, Name: p.Name, CreatedAt: p.CreatedAt, LastUsedAt: p.LastUsedAt, BackedUp: p.BackedUp}
}

func (s *apiServer) ListPasskeys(ctx context.Context, _ ListPasskeysRequestObject) (ListPasskeysResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	list, hasPassword, err := s.deps.Service.Passkeys(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	out := PasskeyList{Items: make([]Passkey, 0, len(list)), HasPassword: hasPassword}
	for _, pk := range list {
		out.Items = append(out.Items, toAPIPasskey(pk))
	}
	return ListPasskeys200JSONResponse(out), nil
}

func (s *apiServer) BeginPasskeyRegistration(ctx context.Context, _ BeginPasskeyRegistrationRequestObject) (BeginPasskeyRegistrationResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	_, r := httpFrom(ctx)
	rp, err := s.relyingParty(r)
	if err != nil {
		return nil, err
	}
	c, err := s.deps.Service.BeginPasskeyRegistration(ctx, p.Session, rp)
	if err != nil {
		return nil, err
	}
	return BeginPasskeyRegistration200JSONResponse(toCeremony(c)), nil
}

func (s *apiServer) AddPasskey(ctx context.Context, req AddPasskeyRequestObject) (AddPasskeyResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	_, r := httpFrom(ctx)
	rp, err := s.relyingParty(r)
	if err != nil {
		return nil, err
	}
	cred, err := json.Marshal(req.Body.Credential)
	if err != nil {
		return nil, service.ErrPasskeyInvalid
	}
	pk, err := s.deps.Service.FinishPasskeyRegistration(ctx, p.Session, rp, req.Body.CeremonyId, req.Body.Name, cred)
	if err != nil {
		return nil, err
	}
	return AddPasskey201JSONResponse(toAPIPasskey(pk)), nil
}

func (s *apiServer) RenamePasskey(ctx context.Context, req RenamePasskeyRequestObject) (RenamePasskeyResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	pk, err := s.deps.Service.RenamePasskey(ctx, p.User.ID, req.PasskeyId, req.Body.Name)
	if err != nil {
		return nil, err
	}
	return RenamePasskey200JSONResponse(toAPIPasskey(pk)), nil
}

func (s *apiServer) DeletePasskey(ctx context.Context, req DeletePasskeyRequestObject) (DeletePasskeyResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.DeletePasskey(ctx, p.Session, req.PasskeyId); err != nil {
		return nil, err
	}
	return DeletePasskey204Response{}, nil
}

func (s *apiServer) GetRecoveryCodeStatus(ctx context.Context, _ GetRecoveryCodeStatusRequestObject) (GetRecoveryCodeStatusResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	n, created, err := s.deps.Service.RecoveryStatus(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	return GetRecoveryCodeStatus200JSONResponse{Remaining: n, CreatedAt: created}, nil
}

func (s *apiServer) CreateRecoveryCodes(ctx context.Context, _ CreateRecoveryCodesRequestObject) (CreateRecoveryCodesResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	codes, err := s.deps.Service.CreateRecoveryCodes(ctx, p.Session)
	if err != nil {
		return nil, err
	}
	return CreateRecoveryCodes201JSONResponse{Codes: codes}, nil
}
