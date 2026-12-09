// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/mail"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/notify"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// NormalizeEmail lower-cases and validates an e-mail address.
func NormalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || len(email) > 254 {
		return "", invalid("/email", "must be a valid e-mail address")
	}
	return email, nil
}

func validDisplayName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 60 {
		return "", invalid("/displayName", "must be 1 to 60 characters")
	}
	// Names appear in e-mails: no line breaks or other control characters
	// that could fake paragraphs or links there.
	if strings.ContainsFunc(name, unicode.IsControl) {
		return "", invalid("/displayName", "must not contain line breaks or control characters")
	}
	return name, nil
}

func validLocale(l string) error {
	if l != "de" && l != "en" {
		return invalid("/locale", "must be de or en")
	}
	return nil
}

func policy(password, field string) error {
	if err := auth.CheckPolicy(password); err != nil {
		return invalid(field, err.Error())
	}
	return nil
}

// CreateOwnerInput is the bootstrap of an instance from the CLI.
type CreateOwnerInput struct {
	Email, DisplayName, Password, Locale string
	HouseholdName, Timezone              string
}

// CreateOwner creates a user with a password and a new household owned by
// them. It is only exposed through the CLI (ADR 0009).
func (s *Service) CreateOwner(ctx context.Context, in CreateOwnerInput) (storage.User, storage.Household, error) {
	return s.createOwner(ctx, in, "cli")
}

func (s *Service) createOwner(ctx context.Context, in CreateOwnerInput, via string) (storage.User, storage.Household, error) {
	var u storage.User
	var h storage.Household
	email, err := NormalizeEmail(in.Email)
	if err != nil {
		return u, h, err
	}
	name, err := validDisplayName(in.DisplayName)
	if err != nil {
		return u, h, err
	}
	if in.Locale == "" {
		in.Locale = "en"
	}
	if err := validLocale(in.Locale); err != nil {
		return u, h, err
	}
	if err := policy(in.Password, "/password"); err != nil {
		return u, h, err
	}
	if err := household.ValidateName(in.HouseholdName); err != nil {
		return u, h, invalid("/householdName", "must be 1 to 80 characters")
	}
	if err := household.ValidateTimezone(in.Timezone); err != nil {
		return u, h, invalid("/timezone", "unknown time zone")
	}
	hash, err := s.hasher.Hash(ctx, in.Password)
	if err != nil {
		return u, h, err
	}
	now := s.now()
	u = storage.User{ID: storage.NewID(), Email: email, DisplayName: name, Locale: in.Locale, CreatedAt: now, UpdatedAt: now}
	err = s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := storage.InsertUser(ctx, tx, u); err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return ErrEmailTaken
			}
			return err
		}
		if err := storage.SetPasswordHash(ctx, tx, u.ID, hash, now); err != nil {
			return err
		}
		h, err = createHousehold(ctx, tx, u.ID, strings.TrimSpace(in.HouseholdName), in.Timezone, now)
		if err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: h.ID, ActorUserID: u.ID, Action: "owner.bootstrapped",
			TargetType: "user", TargetID: u.ID, Details: map[string]any{"via": via}, CreatedAt: now})
	})
	return u, h, err
}

// SetPasswordByEmail resets a password from the CLI and signs the user out
// everywhere.
func (s *Service) SetPasswordByEmail(ctx context.Context, email, password string) error {
	email, err := NormalizeEmail(email)
	if err != nil {
		return err
	}
	if err := policy(password, "/password"); err != nil {
		return err
	}
	u, err := storage.GetUserByEmail(ctx, s.db.R, email)
	if err != nil {
		return err
	}
	hash, err := s.hasher.Hash(ctx, password)
	if err != nil {
		return err
	}
	now := s.now()
	err = s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := storage.SetPasswordHash(ctx, tx, u.ID, hash, now); err != nil {
			return err
		}
		if _, err := storage.DeleteUserSessions(ctx, tx, u.ID, ""); err != nil {
			return err
		}
		apps, err := storage.RevokeUserOAuthGrants(ctx, tx, u.ID, now)
		if err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{ActorUserID: u.ID, Action: "password.reset", TargetType: "user",
			TargetID: u.ID, Details: map[string]any{"via": "cli", "appsRevoked": apps}, CreatedAt: now})
	})
	if err == nil {
		s.securityMail(ctx, u.ID, notify.SecurityPasswordReset)
	}
	return err
}

// NewSession is a freshly created session; Token goes into the cookie and
// is never stored.
type NewSession struct {
	Session storage.Session
	Token   string
	User    storage.User
}

// PasswordLogin checks credentials and creates a session. Unknown accounts
// cost the same time as wrong passwords.
func (s *Service) PasswordLogin(ctx context.Context, email, password, userAgent string) (NewSession, error) {
	var out NewSession
	email, err := NormalizeEmail(email)
	if err != nil || len(password) > auth.MaxPasswordLen*4 {
		s.hasher.VerifyDummy(ctx, password)
		return out, ErrInvalidCredentials
	}
	u, err := storage.GetUserByEmail(ctx, s.db.R, email)
	if errors.Is(err, storage.ErrNotFound) {
		s.hasher.VerifyDummy(ctx, password)
		return out, ErrInvalidCredentials
	}
	if err != nil {
		return out, err
	}
	hash, err := storage.GetPasswordHash(ctx, s.db.R, u.ID)
	if errors.Is(err, storage.ErrNotFound) {
		s.hasher.VerifyDummy(ctx, password)
		return out, s.loginFailed(ctx, u.ID)
	}
	if err != nil {
		return out, err
	}
	rehash, err := s.hasher.Verify(ctx, password, hash)
	if errors.Is(err, auth.ErrMismatch) || (err == nil && u.Disabled) {
		return out, s.loginFailed(ctx, u.ID)
	}
	if err != nil {
		return out, err
	}
	if rehash {
		if h, err := s.hasher.Hash(ctx, password); err == nil {
			_ = storage.SetPasswordHash(ctx, s.db.W, u.ID, h, s.now())
		}
	}
	// With TOTP set up the password is only the first step (ADR 0016).
	// This is checked after the password, so without it nobody learns
	// whether an account uses a second factor.
	if hasTOTP, err := storage.HasConfirmedTOTP(ctx, s.db.R, u.ID); err != nil {
		return out, err
	} else if hasTOTP {
		return out, s.startSecondFactor(ctx, u, userAgent)
	}
	return s.startSession(ctx, u, "password", userAgent)
}

func (s *Service) loginFailed(ctx context.Context, userID string) error {
	_ = storage.InsertAudit(ctx, s.db.W, storage.AuditEvent{ActorUserID: userID, Action: "login.failed", TargetType: "user",
		TargetID: userID, Result: "failure", CreatedAt: s.now()})
	return ErrInvalidCredentials
}

func (s *Service) startSession(ctx context.Context, u storage.User, method, userAgent string) (NewSession, error) {
	return s.startSessionWith(ctx, u, method, userAgent, nil)
}

// startSessionWith also records extra audit details (e.g. the second factor).
func (s *Service) startSessionWith(ctx context.Context, u storage.User, method, userAgent string, details map[string]any) (NewSession, error) {
	now := s.now()
	token := auth.NewToken("")
	sess := storage.Session{
		ID: storage.NewID(), TokenHash: auth.HashToken(token), UserID: u.ID, CSRFToken: auth.NewToken(""),
		Method: method, UserAgent: truncate(userAgent, 200),
		CreatedAt: now, LastSeenAt: now, AuthenticatedAt: now,
		ExpiresAt: now.Add(s.opts.SessionIdle), AbsoluteExpiresAt: now.Add(s.opts.SessionAbsolute),
	}
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := storage.InsertSession(ctx, tx, sess); err != nil {
			return err
		}
		d := map[string]any{"method": method}
		for k, v := range details {
			d[k] = v
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{ActorUserID: u.ID, Action: "login.succeeded", TargetType: "session",
			TargetID: sess.ID, Details: d, CreatedAt: now})
	})
	return NewSession{Session: sess, Token: token, User: u}, err
}

// Authenticate resolves a session cookie value. It extends the sliding
// expiry at most once per TouchInterval.
func (s *Service) Authenticate(ctx context.Context, token string) (storage.Session, storage.User, error) {
	now := s.now()
	sess, err := storage.GetSessionByTokenHash(ctx, s.db.R, auth.HashToken(token), now)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return sess, storage.User{}, ErrUnauthenticated
		}
		return sess, storage.User{}, err
	}
	u, err := storage.GetUser(ctx, s.db.R, sess.UserID)
	if err != nil || u.Disabled {
		return sess, u, ErrUnauthenticated
	}
	if now.Sub(sess.LastSeenAt) >= s.opts.TouchInterval {
		if err := storage.TouchSession(ctx, s.db.W, sess.ID, now, now.Add(s.opts.SessionIdle)); err != nil {
			s.log.WarnContext(ctx, "touch session", slog.Any("error", err))
		}
	}
	return sess, u, nil
}

// Logout ends a session.
func (s *Service) Logout(ctx context.Context, userID, sessionID string) error {
	err := storage.DeleteSession(ctx, s.db.W, userID, sessionID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	return err
}

// Me returns the user and their households.
func (s *Service) Me(ctx context.Context, userID string) (storage.User, []storage.HouseholdSummary, error) {
	u, err := storage.GetUser(ctx, s.db.R, userID)
	if err != nil {
		return u, nil, err
	}
	hs, err := storage.ListUserHouseholds(ctx, s.db.R, userID)
	return u, hs, err
}

// UpdateMe changes display name and/or locale.
func (s *Service) UpdateMe(ctx context.Context, userID string, displayName, locale *string, navTabs *[]string) (storage.User, error) {
	u, err := storage.GetUser(ctx, s.db.R, userID)
	if err != nil {
		return u, err
	}
	if displayName != nil {
		if u.DisplayName, err = validDisplayName(*displayName); err != nil {
			return u, err
		}
	}
	if locale != nil {
		if err := validLocale(*locale); err != nil {
			return u, err
		}
		u.Locale = *locale
	}
	if navTabs != nil {
		if u.NavTabs, err = validNavTabs(*navTabs); err != nil {
			return u, err
		}
	}
	u.UpdatedAt = s.now()
	return u, storage.UpdateUserProfile(ctx, s.db.W, u.ID, u.DisplayName, u.Locale, u.NavTabs, u.UpdatedAt)
}

// ChangePassword verifies the current password, stores the new one and
// signs out all other sessions.
func (s *Service) ChangePassword(ctx context.Context, userID string, sess storage.Session, current, next string) error {
	if err := policy(next, "/newPassword"); err != nil {
		return err
	}
	sessionID := sess.ID
	hash, err := storage.GetPasswordHash(ctx, s.db.R, userID)
	if err == nil {
		// Guessing the current password from a stolen session is slowed
		// down like a sign-in.
		if ok, wait := s.passwordLimit.Allow(userID); !ok {
			return &RateLimitedError{Wait: wait}
		}
		if _, err := s.hasher.Verify(ctx, current, hash); err != nil {
			if errors.Is(err, auth.ErrMismatch) {
				return invalid("/currentPassword", "does not match")
			}
			return err
		}
		s.passwordLimit.Reset(userID)
	} else if errors.Is(err, storage.ErrNotFound) {
		// Accounts without a password (passkey or OIDC only) may set one
		// after a recent sign-in with their other credential, so a
		// long-lived session alone cannot add a password.
		if err := s.RequireRecentAuth(sess); err != nil {
			return err
		}
	} else {
		return err
	}
	newHash, err := s.hasher.Hash(ctx, next)
	if err != nil {
		return err
	}
	now := s.now()
	err = s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := storage.SetPasswordHash(ctx, tx, userID, newHash, now); err != nil {
			return err
		}
		n, err := storage.DeleteUserSessions(ctx, tx, userID, sessionID)
		if err != nil {
			return err
		}
		// Connected AI apps reconnect, too: a password change often
		// follows a suspicion.
		apps, err := storage.RevokeUserOAuthGrants(ctx, tx, userID, now)
		if err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{ActorUserID: userID, Action: "password.changed", TargetType: "user",
			TargetID: userID, Details: map[string]any{"otherSessionsRevoked": n, "appsRevoked": apps}, CreatedAt: now})
	})
	if err == nil {
		s.securityMail(ctx, userID, notify.SecurityPasswordChanged)
	}
	return err
}

// Sessions lists the active sessions of a user.
func (s *Service) Sessions(ctx context.Context, userID string) ([]storage.Session, error) {
	return storage.ListUserSessions(ctx, s.db.R, userID, s.now())
}

// RevokeSession ends one of the user's sessions.
func (s *Service) RevokeSession(ctx context.Context, userID, sessionID string) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := storage.DeleteSession(ctx, tx, userID, sessionID); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{ActorUserID: userID, Action: "session.revoked", TargetType: "session",
			TargetID: sessionID, CreatedAt: now})
	})
}

// PurgeExpired removes expired sessions.
func (s *Service) PurgeExpired(ctx context.Context) (int64, error) {
	if _, err := storage.PurgeExpiredPendingLogins(ctx, s.db.W, s.now()); err != nil {
		return 0, err
	}
	return storage.PurgeExpiredSessions(ctx, s.db.W, s.now())
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// NavTabs are the main tabs of the PWA in their default order. Members may
// reorder them and hide some; at least one stays.
var NavTabs = []string{"overview", "vote", "plan", "shopping", "ratings"}

func validNavTabs(tabs []string) ([]string, error) {
	if len(tabs) == 0 {
		return nil, invalid("/navTabs", "keep at least one tab")
	}
	seen := map[string]bool{}
	for _, t := range tabs {
		if !slices.Contains(NavTabs, t) {
			return nil, invalid("/navTabs", "unknown tab "+t)
		}
		if seen[t] {
			return nil, invalid("/navTabs", "tab "+t+" twice")
		}
		seen[t] = true
	}
	if slices.Equal(tabs, NavTabs) {
		return nil, nil // the default: later default changes reach this member
	}
	return slices.Clone(tabs), nil
}
