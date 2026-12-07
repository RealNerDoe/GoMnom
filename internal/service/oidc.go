// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/config"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// OIDC errors.
var (
	ErrOIDCDisabled      = errors.New("OIDC sign-in is not configured")
	ErrOIDCUnavailable   = errors.New("the identity provider cannot be reached")
	ErrOIDCFailed        = errors.New("OIDC sign-in failed")
	ErrOIDCUnlinked      = errors.New("no account is linked to this identity")
	ErrOIDCAlreadyLinked = errors.New("this identity is already linked to an account")
)

const oidcStateTTL = 10 * time.Minute

// oidcClient discovers the provider lazily and caches it, so an identity
// provider that is down at startup does not stop GoMnom.
type oidcClient struct {
	cfg      config.OIDC
	http     *http.Client
	mu       sync.Mutex
	provider *oidc.Provider
}

// ConfigureOIDC enables OIDC sign-in. client may be nil (default client
// with a timeout).
func (s *Service) ConfigureOIDC(cfg config.OIDC, client *http.Client) {
	if !cfg.Enabled() {
		s.oidc = nil
		return
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	s.oidc = &oidcClient{cfg: cfg, http: client}
}

// OIDCDisplayName returns the button label, or "" when OIDC is off.
func (s *Service) OIDCDisplayName() string {
	if s.oidc == nil {
		return ""
	}
	return s.oidc.cfg.DisplayName
}

func (o *oidcClient) ctx(ctx context.Context) context.Context {
	return oidc.ClientContext(ctx, o.http)
}

func (o *oidcClient) get(ctx context.Context) (*oidc.Provider, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.provider != nil {
		return o.provider, nil
	}
	p, err := oidc.NewProvider(o.ctx(ctx), o.cfg.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOIDCUnavailable, err)
	}
	o.provider = p
	return p, nil
}

func (o *oidcClient) oauth(p *oidc.Provider, redirectURL string) *oauth2.Config {
	return &oauth2.Config{ClientID: o.cfg.ClientID, ClientSecret: o.cfg.ClientSecret, Endpoint: p.Endpoint(),
		RedirectURL: redirectURL, Scopes: o.cfg.Scopes}
}

// StartOIDC creates an authorization request and returns the URL to send
// the browser to and the state value, which the caller must also bind to
// the browser (cookie). mode is "login" or "link" (userID required).
func (s *Service) StartOIDC(ctx context.Context, mode, userID, next, redirectURL string) (string, string, error) {
	if s.oidc == nil {
		return "", "", ErrOIDCDisabled
	}
	p, err := s.oidc.get(ctx)
	if err != nil {
		return "", "", err
	}
	state, nonce, verifier := auth.NewToken(""), auth.NewToken(""), oauth2.GenerateVerifier()
	st := storage.OIDCState{ID: auth.HashToken(state), Mode: mode, UserID: userID, Nonce: nonce, Verifier: verifier,
		NextPath: next, ExpiresAt: s.now().Add(oidcStateTTL)}
	if err := storage.InsertOIDCState(ctx, s.db.W, st); err != nil {
		return "", "", err
	}
	_ = storage.PurgeExpiredOIDCStates(ctx, s.db.W, s.now())
	url := s.oidc.oauth(p, redirectURL).AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
	return url, state, nil
}

// OIDCResult describes a finished authorization.
type OIDCResult struct {
	Mode    string
	Next    string
	Session *NewSession // set for mode "login"
}

type oidcClaims struct {
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
}

// FinishOIDC handles the callback: it consumes the state, exchanges the
// code (with the PKCE verifier), verifies the ID token and its nonce, then
// signs in (mode login) or links the identity (mode link). Accounts are
// never matched by e-mail address.
func (s *Service) FinishOIDC(ctx context.Context, state, code, redirectURL, userAgent string) (OIDCResult, error) {
	var res OIDCResult
	if s.oidc == nil {
		return res, ErrOIDCDisabled
	}
	now := s.now()
	st, err := storage.TakeOIDCState(ctx, s.db.W, auth.HashToken(state), now)
	if err != nil {
		return res, ErrOIDCFailed
	}
	res.Mode, res.Next = st.Mode, st.NextPath
	p, err := s.oidc.get(ctx)
	if err != nil {
		return res, err
	}
	tok, err := s.oidc.oauth(p, redirectURL).Exchange(s.oidc.ctx(ctx), code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		s.log.InfoContext(ctx, "oidc code exchange failed", "error", err.Error())
		return res, ErrOIDCFailed
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok || raw == "" {
		return res, ErrOIDCFailed
	}
	idt, err := p.Verifier(&oidc.Config{ClientID: s.oidc.cfg.ClientID, Now: s.now}).Verify(s.oidc.ctx(ctx), raw)
	if err != nil {
		s.log.InfoContext(ctx, "oidc id token rejected", "error", err.Error())
		return res, ErrOIDCFailed
	}
	if !auth.Equal(idt.Nonce, st.Nonce) {
		return res, ErrOIDCFailed
	}
	var claims oidcClaims
	if err := idt.Claims(&claims); err != nil {
		return res, ErrOIDCFailed
	}
	issuer := idt.Issuer

	switch st.Mode {
	case "link":
		ident := storage.OIDCIdentity{ID: storage.NewID(), UserID: st.UserID, Issuer: issuer, Subject: idt.Subject,
			Email: truncate(claims.Email, 254), CreatedAt: now}
		err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
			if err := storage.InsertOIDCIdentity(ctx, tx, ident); err != nil {
				if errors.Is(err, storage.ErrConflict) {
					return ErrOIDCAlreadyLinked
				}
				return err
			}
			return storage.InsertAudit(ctx, tx, storage.AuditEvent{ActorUserID: st.UserID, Action: "oidc.linked", TargetType: "oidc_identity",
				TargetID: ident.ID, CreatedAt: now})
		})
		return res, err
	case "login":
		ident, err := storage.GetOIDCIdentity(ctx, s.db.R, issuer, idt.Subject)
		if errors.Is(err, storage.ErrNotFound) {
			return res, ErrOIDCUnlinked
		}
		if err != nil {
			return res, err
		}
		u, err := storage.GetUser(ctx, s.db.R, ident.UserID)
		if err != nil || u.Disabled {
			return res, ErrOIDCFailed
		}
		_ = storage.TouchOIDCIdentity(ctx, s.db.W, ident.ID, truncate(claims.Email, 254), now)
		ns, err := s.startSession(ctx, u, "oidc", userAgent)
		if err != nil {
			return res, err
		}
		res.Session = &ns
		return res, nil
	}
	return res, ErrOIDCFailed
}

// AbandonOIDC consumes the state of a request the user canceled at the
// provider and reports its mode, so the caller can redirect sensibly.
func (s *Service) AbandonOIDC(ctx context.Context, state string) string {
	st, err := storage.TakeOIDCState(ctx, s.db.W, auth.HashToken(state), s.now())
	if err != nil {
		return ""
	}
	return st.Mode
}

// OIDCIdentities lists the identities linked to a user.
func (s *Service) OIDCIdentities(ctx context.Context, userID string) ([]storage.OIDCIdentity, error) {
	return storage.ListOIDCIdentities(ctx, s.db.R, userID)
}

// UnlinkOIDCIdentity removes a link unless it is the last way to sign in.
func (s *Service) UnlinkOIDCIdentity(ctx context.Context, sess storage.Session, id string) error {
	if err := s.RequireRecentAuth(sess); err != nil {
		return err
	}
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		n, err := storage.CountSignInMethods(ctx, tx, sess.UserID)
		if err != nil {
			return err
		}
		ids, err := storage.ListOIDCIdentities(ctx, tx, sess.UserID)
		if err != nil {
			return err
		}
		found := false
		for _, i := range ids {
			found = found || i.ID == id
		}
		if !found {
			return ErrNotFound
		}
		if n <= 1 {
			return ErrLastCredential
		}
		if err := storage.DeleteOIDCIdentity(ctx, tx, sess.UserID, id); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{ActorUserID: sess.UserID, Action: "oidc.unlinked", TargetType: "oidc_identity",
			TargetID: id, CreatedAt: now})
	})
}
