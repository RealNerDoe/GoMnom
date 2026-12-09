// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/RealNerDoe/GoMnom/internal/notify"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Passkey errors.
var (
	ErrReauthRequired = errors.New("recent sign-in required")
	ErrPasskeyFailed  = errors.New("passkey verification failed")
	ErrPasskeyInvalid = errors.New("passkey registration could not be verified")
	ErrLastCredential = errors.New("this is the last way to sign in")
)

// ReauthWindow is how long a sign-in counts as recent for sensitive actions.
const ReauthWindow = 10 * time.Minute

const ceremonyTTL = 5 * time.Minute

// RelyingParty identifies this instance towards authenticators. The HTTP
// layer derives it from GOMNOM_PUBLIC_BASE_URL or the request.
type RelyingParty struct {
	ID     string // host name, e.g. meals.example.org
	Origin string // scheme://host[:port]
}

func (s *Service) webAuthn(rp RelyingParty) (*webauthn.WebAuthn, error) {
	return webauthn.New(&webauthn.Config{
		RPID:          rp.ID,
		RPDisplayName: "GoMnom",
		RPOrigins:     []string{rp.Origin},
	})
}

// waUser adapts an account to the WebAuthn library. The user handle is the
// opaque account ID, never the e-mail address.
type waUser struct {
	user  storage.User
	creds []webauthn.Credential
	rows  []storage.PasskeyRow
}

func (u *waUser) WebAuthnID() []byte                         { return []byte(u.user.ID) }
func (u *waUser) WebAuthnName() string                       { return u.user.Email }
func (u *waUser) WebAuthnDisplayName() string                { return u.user.DisplayName }
func (u *waUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

func (s *Service) loadWAUser(ctx context.Context, q storage.Querier, userID string) (*waUser, error) {
	u, err := storage.GetUser(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	rows, err := storage.ListPasskeys(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	out := &waUser{user: u, rows: rows}
	for _, r := range rows {
		var c webauthn.Credential
		if err := json.Unmarshal([]byte(r.Credential), &c); err != nil {
			return nil, fmt.Errorf("decode passkey %s: %w", r.ID, err)
		}
		out.creds = append(out.creds, c)
	}
	return out, nil
}

// RequireRecentAuth enforces a sign-in within ReauthWindow.
func (s *Service) RequireRecentAuth(sess storage.Session) error {
	if s.now().Sub(sess.AuthenticatedAt) > ReauthWindow {
		return ErrReauthRequired
	}
	return nil
}

// Reauthenticate confirms the password and refreshes the session's
// authentication time. With TOTP set up, the password alone is not
// enough: code must be a current TOTP code (ADR 0016).
func (s *Service) Reauthenticate(ctx context.Context, userID, sessionID, password, code string) error {
	hash, err := storage.GetPasswordHash(ctx, s.db.R, userID)
	if errors.Is(err, storage.ErrNotFound) {
		s.hasher.VerifyDummy(ctx, password)
		return invalid("/password", "no password is set for this account; confirm with a passkey instead")
	}
	if err != nil {
		return err
	}
	if _, err := s.hasher.Verify(ctx, password, hash); err != nil {
		if errors.Is(err, errMismatch()) {
			return invalid("/password", "does not match")
		}
		return err
	}
	hasTOTP, err := storage.HasConfirmedTOTP(ctx, s.db.R, userID)
	if err != nil {
		return err
	}
	if hasTOTP {
		if code == "" {
			return invalid("/code", "enter the code from your authenticator app")
		}
		if err := s.checkTOTP(ctx, userID, code); errors.Is(err, ErrSecondFactorFailed) {
			return invalid("/code", "does not match")
		} else if err != nil {
			return err
		}
	}
	return storage.SetSessionAuthenticated(ctx, s.db.W, userID, sessionID, s.now())
}

// Ceremony is returned to the client to start a WebAuthn ceremony.
type Ceremony struct {
	ID      string
	Options json.RawMessage // the "publicKey" member
}

func (s *Service) storeCeremony(ctx context.Context, userID, kind string, sd *webauthn.SessionData, options any) (Ceremony, error) {
	session, err := json.Marshal(sd)
	if err != nil {
		return Ceremony{}, err
	}
	opts, err := json.Marshal(options)
	if err != nil {
		return Ceremony{}, err
	}
	c := storage.Ceremony{ID: storage.NewID(), UserID: userID, Kind: kind, Session: string(session), ExpiresAt: s.now().Add(ceremonyTTL)}
	if err := storage.InsertCeremony(ctx, s.db.W, c); err != nil {
		return Ceremony{}, err
	}
	return Ceremony{ID: c.ID, Options: opts}, nil
}

// BeginPasskeyRegistration starts adding a passkey to the signed-in user.
func (s *Service) BeginPasskeyRegistration(ctx context.Context, sess storage.Session, rp RelyingParty) (Ceremony, error) {
	if err := s.RequireRecentAuth(sess); err != nil {
		return Ceremony{}, err
	}
	wa, err := s.webAuthn(rp)
	if err != nil {
		return Ceremony{}, err
	}
	u, err := s.loadWAUser(ctx, s.db.R, sess.UserID)
	if err != nil {
		return Ceremony{}, err
	}
	exclude := make([]protocol.CredentialDescriptor, 0, len(u.creds))
	for _, c := range u.creds {
		exclude = append(exclude, c.Descriptor())
	}
	creation, sd, err := wa.BeginRegistration(u,
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationRequired,
		}),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation),
		webauthn.WithExclusions(exclude),
	)
	if err != nil {
		return Ceremony{}, err
	}
	return s.storeCeremony(ctx, sess.UserID, "register", sd, creation.Response)
}

// Passkey is a passkey as shown to its owner.
type Passkey struct {
	ID         string
	Name       string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	BackedUp   bool
}

func toPasskey(r storage.PasskeyRow) Passkey {
	p := Passkey{ID: r.ID, Name: r.Name, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt}
	var c webauthn.Credential
	if json.Unmarshal([]byte(r.Credential), &c) == nil {
		p.BackedUp = c.Flags.BackupState
	}
	return p
}

func validPasskeyName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 60 {
		return "", invalid("/name", "must be 1 to 60 characters")
	}
	return name, nil
}

// FinishPasskeyRegistration verifies the authenticator response and stores
// the new passkey.
func (s *Service) FinishPasskeyRegistration(ctx context.Context, sess storage.Session, rp RelyingParty, ceremonyID, name string, credential json.RawMessage) (Passkey, error) {
	name, err := validPasskeyName(name)
	if err != nil {
		return Passkey{}, err
	}
	if err := s.RequireRecentAuth(sess); err != nil {
		return Passkey{}, err
	}
	now := s.now()
	c, err := storage.TakeCeremony(ctx, s.db.W, ceremonyID, "register", now)
	if err != nil || c.UserID != sess.UserID {
		return Passkey{}, ErrPasskeyInvalid
	}
	var sd webauthn.SessionData
	if err := json.Unmarshal([]byte(c.Session), &sd); err != nil {
		return Passkey{}, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(credential)
	if err != nil {
		return Passkey{}, ErrPasskeyInvalid
	}
	wa, err := s.webAuthn(rp)
	if err != nil {
		return Passkey{}, err
	}
	u, err := s.loadWAUser(ctx, s.db.R, sess.UserID)
	if err != nil {
		return Passkey{}, err
	}
	cred, err := wa.CreateCredential(u, sd, parsed)
	if err != nil {
		s.log.InfoContext(ctx, "passkey registration rejected", "error", err.Error())
		return Passkey{}, ErrPasskeyInvalid
	}
	blob, err := json.Marshal(cred)
	if err != nil {
		return Passkey{}, err
	}
	row := storage.PasskeyRow{ID: storage.NewID(), UserID: sess.UserID, CredentialID: base64.RawURLEncoding.EncodeToString(cred.ID),
		Name: name, Credential: string(blob), CreatedAt: now}
	err = s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := storage.InsertPasskey(ctx, tx, row); err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return ErrPasskeyInvalid
			}
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{ActorUserID: sess.UserID, Action: "passkey.added", TargetType: "passkey",
			TargetID: row.ID, CreatedAt: now})
	})
	if err == nil {
		s.securityMail(ctx, sess.UserID, notify.SecurityPasskeyAdded)
	}
	return toPasskey(row), err
}

// BeginPasskeyLogin starts a discoverable (usernameless) sign-in.
func (s *Service) BeginPasskeyLogin(ctx context.Context, rp RelyingParty) (Ceremony, error) {
	wa, err := s.webAuthn(rp)
	if err != nil {
		return Ceremony{}, err
	}
	assertion, sd, err := wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return Ceremony{}, err
	}
	return s.storeCeremony(ctx, "", "login", sd, assertion.Response)
}

// FinishPasskeyLogin verifies an assertion and starts a session.
func (s *Service) FinishPasskeyLogin(ctx context.Context, rp RelyingParty, ceremonyID string, credential json.RawMessage, userAgent string) (NewSession, error) {
	now := s.now()
	c, err := storage.TakeCeremony(ctx, s.db.W, ceremonyID, "login", now)
	if err != nil {
		return NewSession{}, ErrPasskeyFailed
	}
	var sd webauthn.SessionData
	if err := json.Unmarshal([]byte(c.Session), &sd); err != nil {
		return NewSession{}, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(credential)
	if err != nil {
		return NewSession{}, ErrPasskeyFailed
	}
	wa, err := s.webAuthn(rp)
	if err != nil {
		return NewSession{}, err
	}
	var found *waUser
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		u, err := s.loadWAUser(ctx, s.db.R, string(userHandle))
		if err != nil {
			return nil, err
		}
		found = u
		return u, nil
	}
	_, cred, err := wa.ValidatePasskeyLogin(handler, sd, parsed)
	if err != nil || found == nil || found.user.Disabled {
		if found != nil {
			_ = storage.InsertAudit(ctx, s.db.W, storage.AuditEvent{ActorUserID: found.user.ID, Action: "login.failed", TargetType: "user",
				TargetID: found.user.ID, Result: "failure", Details: map[string]any{"method": "passkey"}, CreatedAt: now})
		}
		return NewSession{}, ErrPasskeyFailed
	}
	if cred.Authenticator.CloneWarning {
		// The signature counter went backwards: possibly a cloned authenticator.
		return NewSession{}, ErrPasskeyFailed
	}
	credID := base64.RawURLEncoding.EncodeToString(cred.ID)
	blob, err := json.Marshal(cred)
	if err != nil {
		return NewSession{}, err
	}
	for _, r := range found.rows {
		if r.CredentialID == credID {
			if err := storage.UpdatePasskeyAfterLogin(ctx, s.db.W, r.ID, string(blob), now); err != nil {
				return NewSession{}, err
			}
		}
	}
	return s.startSession(ctx, found.user, "passkey", userAgent)
}

// Passkeys lists the passkeys of a user and whether a password is set.
func (s *Service) Passkeys(ctx context.Context, userID string) ([]Passkey, bool, error) {
	rows, err := storage.ListPasskeys(ctx, s.db.R, userID)
	if err != nil {
		return nil, false, err
	}
	out := make([]Passkey, 0, len(rows))
	for _, r := range rows {
		out = append(out, toPasskey(r))
	}
	_, err = storage.GetPasswordHash(ctx, s.db.R, userID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return nil, false, err
	}
	return out, err == nil, nil
}

// RenamePasskey changes a passkey's label.
func (s *Service) RenamePasskey(ctx context.Context, userID, id, name string) (Passkey, error) {
	name, err := validPasskeyName(name)
	if err != nil {
		return Passkey{}, err
	}
	if err := storage.RenamePasskey(ctx, s.db.W, userID, id, name); err != nil {
		return Passkey{}, err
	}
	row, err := storage.GetPasskey(ctx, s.db.R, userID, id)
	return toPasskey(row), err
}

// DeletePasskey removes a passkey unless it is the last way to sign in.
func (s *Service) DeletePasskey(ctx context.Context, sess storage.Session, id string) error {
	if err := s.RequireRecentAuth(sess); err != nil {
		return err
	}
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := storage.GetPasskey(ctx, tx, sess.UserID, id); err != nil {
			return err
		}
		n, err := storage.CountSignInMethods(ctx, tx, sess.UserID)
		if err != nil {
			return err
		}
		if n <= 1 {
			return ErrLastCredential
		}
		if err := storage.DeletePasskey(ctx, tx, sess.UserID, id); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{ActorUserID: sess.UserID, Action: "passkey.removed", TargetType: "passkey",
			TargetID: id, CreatedAt: now})
	})
	if err == nil {
		s.securityMail(ctx, sess.UserID, notify.SecurityPasskeyRemoved)
	}
	return err
}

// PurgeExpiredCeremonies removes stale WebAuthn ceremonies.
func (s *Service) PurgeExpiredCeremonies(ctx context.Context) (int64, error) {
	return storage.PurgeExpiredCeremonies(ctx, s.db.W, s.now())
}
