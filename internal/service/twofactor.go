// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/notify"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Two-factor authentication (ADR 0016).
const (
	PendingLoginTTL         = 5 * time.Minute
	pendingLoginMaxAttempts = 5
	totpIssuer              = "GoMnom"
	totpKeySecret           = "totp_key" // instance secret when no key is configured
)

// Second factors offered after the password.
const (
	FactorTOTP     = "totp"
	FactorPasskey  = "passkey"
	FactorRecovery = "recovery"
)

// Requirement modes of GOMNOM_REQUIRE_2FA.
const (
	Require2FAOff      = "off"
	Require2FAManagers = "managers"
	Require2FAAll      = "all"
)

// Two-factor errors.
var (
	ErrSecondFactorFailed        = errors.New("second factor not accepted")
	ErrSecondFactorExpired       = errors.New("pending sign-in expired or used up")
	ErrSecondFactorSetupRequired = errors.New("set up a second factor first")
)

// SecondFactorChallenge is returned instead of a session when the
// password was right and a second factor is set up.
type SecondFactorChallenge struct {
	Token     string
	Factors   []string
	ExpiresAt time.Time
}

func (c *SecondFactorChallenge) Error() string { return "second factor required" }

type twoFactorRuntime struct {
	require string
	sealer  *auth.Sealer // nil until ConfigureTwoFactor ran
}

// TOTPKeyResult describes where the TOTP key came from.
type TOTPKeyResult struct {
	Generated  bool // created now and stored in the database
	FromDB     bool // taken from the database (no GOMNOM_TOTP_KEY)
	Unreadable int  // confirmed setups the key cannot decrypt
}

// ConfigureTwoFactor sets the requirement mode and the key for TOTP
// secrets: the configured key, or one generated on first start and kept
// in the database like the VAPID key.
func (s *Service) ConfigureTwoFactor(ctx context.Context, require, configuredKey string) (TOTPKeyResult, error) {
	var res TOTPKeyResult
	if require == "" {
		require = Require2FAOff
	}
	key := configuredKey
	if key == "" {
		res.FromDB = true
		stored, err := storage.InstanceSecret(ctx, s.db.R, totpKeySecret)
		if errors.Is(err, storage.ErrNotFound) {
			if stored, err = storage.PutInstanceSecret(ctx, s.db.W, totpKeySecret, auth.NewKey(), s.now()); err != nil {
				return res, err
			}
			res.Generated = true
		} else if err != nil {
			return res, err
		}
		key = stored
	}
	raw, err := auth.ParseKey(key)
	if err != nil {
		return res, fmt.Errorf("totp key: %w", err)
	}
	sealer, err := auth.NewSealer(raw)
	if err != nil {
		return res, err
	}
	creds, err := storage.ListConfirmedTOTP(ctx, s.db.R)
	if err != nil {
		return res, err
	}
	for _, c := range creds {
		if _, err := sealer.Open(c.Secret, c.UserID); err != nil {
			res.Unreadable++
		}
	}
	s.twoFactor = twoFactorRuntime{require: require, sealer: sealer}
	return res, nil
}

// RequireTwoFactorMode returns the configured requirement.
func (s *Service) RequireTwoFactorMode() string {
	if s.twoFactor.require == "" {
		return Require2FAOff
	}
	return s.twoFactor.require
}

// SecondFactorSetupRequired reports whether the instance requires a
// second factor from this account and it is missing. It is checked on
// every request, so it applies to running sessions too. Accounts without
// a password (passkey or OIDC only) have no weak path and meet it.
func (s *Service) SecondFactorSetupRequired(ctx context.Context, userID string) (bool, error) {
	switch s.RequireTwoFactorMode() {
	case Require2FAAll:
	case Require2FAManagers:
		manages, err := storage.ManagesAnyHousehold(ctx, s.db.R, userID)
		if err != nil || !manages {
			return false, err
		}
	default:
		return false, nil
	}
	hasTOTP, err := storage.HasConfirmedTOTP(ctx, s.db.R, userID)
	if err != nil || hasTOTP {
		return false, err
	}
	return storage.HasPassword(ctx, s.db.R, userID)
}

// TOTPEnabled reports whether the user has a confirmed TOTP device.
func (s *Service) TOTPEnabled(ctx context.Context, userID string) (bool, error) {
	return storage.HasConfirmedTOTP(ctx, s.db.R, userID)
}

// TOTPStatus describes the TOTP device of a user.
type TOTPStatus struct {
	Enabled     bool
	ConfirmedAt *time.Time
	Required    bool // the instance requires a second factor from this account
}

// GetTOTPStatus returns the TOTP state of a user.
func (s *Service) GetTOTPStatus(ctx context.Context, userID string) (TOTPStatus, error) {
	var st TOTPStatus
	c, err := storage.GetTOTP(ctx, s.db.R, userID)
	switch {
	case err == nil:
		st.Enabled, st.ConfirmedAt = c.ConfirmedAt != nil, c.ConfirmedAt
	case !errors.Is(err, storage.ErrNotFound):
		return st, err
	}
	switch s.RequireTwoFactorMode() {
	case Require2FAAll:
		st.Required = true
	case Require2FAManagers:
		if st.Required, err = storage.ManagesAnyHousehold(ctx, s.db.R, userID); err != nil {
			return st, err
		}
	}
	return st, nil
}

// TOTPSetup is shown once while setting up TOTP.
type TOTPSetup struct {
	Secret string // base32 for manual entry
	URI    string // otpauth:// URI
	QRCode string // SVG of the URI
}

func (s *Service) sealer() (*auth.Sealer, error) {
	if s.twoFactor.sealer == nil {
		return nil, errors.New("two-factor authentication is not configured")
	}
	return s.twoFactor.sealer, nil
}

// BeginTOTPSetup creates a new secret. It becomes active only after a
// valid code was confirmed; until then a new setup replaces it.
func (s *Service) BeginTOTPSetup(ctx context.Context, sess storage.Session) (TOTPSetup, error) {
	if err := s.RequireRecentAuth(sess); err != nil {
		return TOTPSetup{}, err
	}
	sealer, err := s.sealer()
	if err != nil {
		return TOTPSetup{}, err
	}
	u, err := storage.GetUser(ctx, s.db.R, sess.UserID)
	if err != nil {
		return TOTPSetup{}, err
	}
	secret := auth.NewTOTPSecret()
	if err := storage.StartTOTPSetup(ctx, s.db.W, u.ID, sealer.Seal(secret, u.ID), s.now()); err != nil {
		return TOTPSetup{}, err
	}
	uri := auth.TOTPURI(secret, totpIssuer, u.Email)
	qr, err := auth.QRCodeSVG(uri)
	if err != nil {
		return TOTPSetup{}, err
	}
	return TOTPSetup{Secret: auth.TOTPSecretText(secret), URI: uri, QRCode: qr}, nil
}

// ConfirmTOTP activates the setup with a valid code. If the account has
// no recovery codes yet, ten are created and returned (shown once).
func (s *Service) ConfirmTOTP(ctx context.Context, sess storage.Session, code string) ([]string, error) {
	if err := s.RequireRecentAuth(sess); err != nil {
		return nil, err
	}
	sealer, err := s.sealer()
	if err != nil {
		return nil, err
	}
	c, err := storage.GetTOTP(ctx, s.db.R, sess.UserID)
	if errors.Is(err, storage.ErrNotFound) || (err == nil && c.ConfirmedAt != nil) {
		return nil, invalid("/code", "start the setup first")
	}
	if err != nil {
		return nil, err
	}
	secret, err := sealer.Open(c.Secret, sess.UserID)
	if err != nil {
		return nil, invalid("/code", "start the setup again")
	}
	now := s.now()
	step, ok := auth.VerifyTOTP(secret, code, now, 0)
	if !ok {
		return nil, invalid("/code", "does not match; check the time on your device")
	}
	remaining, _, err := storage.RecoveryCodeStatus(ctx, s.db.R, sess.UserID)
	if err != nil {
		return nil, err
	}
	var codes []string
	err = s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := storage.ConfirmTOTP(ctx, tx, sess.UserID, step, now); err != nil {
			return err
		}
		if remaining == 0 {
			hashes := make([]string, RecoveryCodeCount)
			codes = make([]string, RecoveryCodeCount)
			for i := range codes {
				codes[i] = newRecoveryCode()
				hashes[i] = hashRecoveryCode(codes[i])
			}
			if err := storage.ReplaceRecoveryCodes(ctx, tx, sess.UserID, hashes, now); err != nil {
				return err
			}
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{ActorUserID: sess.UserID, Action: "totp.enabled", TargetType: "user",
			TargetID: sess.UserID, Details: map[string]any{"recoveryCodesCreated": remaining == 0}, CreatedAt: now})
	})
	if errors.Is(err, storage.ErrNotFound) {
		return nil, invalid("/code", "start the setup first")
	}
	if err != nil {
		return nil, err
	}
	s.securityMail(ctx, sess.UserID, notify.SecurityTOTPEnabled)
	return codes, nil
}

// RemoveTOTP deletes the TOTP device (or an unfinished setup).
func (s *Service) RemoveTOTP(ctx context.Context, sess storage.Session) error {
	if err := s.RequireRecentAuth(sess); err != nil {
		return err
	}
	c, err := storage.GetTOTP(ctx, s.db.R, sess.UserID)
	if err != nil {
		return err
	}
	now := s.now()
	err = s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := storage.DeleteTOTP(ctx, tx, sess.UserID); err != nil {
			return err
		}
		if c.ConfirmedAt == nil {
			return nil
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{ActorUserID: sess.UserID, Action: "totp.disabled", TargetType: "user",
			TargetID: sess.UserID, CreatedAt: now})
	})
	if err == nil && c.ConfirmedAt != nil {
		s.securityMail(ctx, sess.UserID, notify.SecurityTOTPDisabled)
	}
	return err
}

// ResetTOTPByEmail removes the TOTP device of an account for the
// operator CLI when the person lost it. It reports whether one existed.
func (s *Service) ResetTOTPByEmail(ctx context.Context, email string) (bool, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return false, err
	}
	u, err := storage.GetUserByEmail(ctx, s.db.R, email)
	if err != nil {
		return false, err
	}
	now := s.now()
	err = s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := storage.DeleteTOTP(ctx, tx, u.ID); err != nil {
			return err
		}
		if err := storage.DeleteUserPendingLogins(ctx, tx, u.ID); err != nil {
			return err
		}
		if _, err := storage.RevokeUserOAuthGrants(ctx, tx, u.ID, now); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{Action: "totp.reset", TargetType: "user", TargetID: u.ID,
			Details: map[string]any{"via": "cli"}, CreatedAt: now})
	})
	if errors.Is(err, storage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s.securityMail(ctx, u.ID, notify.SecurityTOTPReset)
	return true, nil
}

// securityMail tells the person about a change to their sign-in, if
// e-mail is set up. It goes to the account address, verified or not, and
// a failure does not undo the change.
func (s *Service) securityMail(ctx context.Context, userID, event string) {
	if s.notifyCfg.Mail == nil {
		return
	}
	u, err := storage.GetUser(ctx, s.db.R, userID)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if err := s.notifyCfg.Mail.Send(ctx, u.Email, notify.SecurityMail(u.Locale, event)); err != nil {
		s.log.WarnContext(ctx, "security mail not sent", "event", event, "error", err.Error())
	}
}

// startSecondFactor creates a pending sign-in after a correct password.
func (s *Service) startSecondFactor(ctx context.Context, u storage.User, userAgent string) error {
	now := s.now()
	token := auth.NewToken("")
	p := storage.PendingLogin{TokenHash: auth.HashToken(token), UserID: u.ID, UserAgent: truncate(userAgent, 200),
		CreatedAt: now, ExpiresAt: now.Add(PendingLoginTTL)}
	if err := storage.InsertPendingLogin(ctx, s.db.W, p); err != nil {
		return err
	}
	factors := []string{FactorTOTP}
	if pks, err := storage.ListPasskeys(ctx, s.db.R, u.ID); err == nil && len(pks) > 0 {
		factors = append(factors, FactorPasskey)
	}
	if n, _, err := storage.RecoveryCodeStatus(ctx, s.db.R, u.ID); err == nil && n > 0 {
		factors = append(factors, FactorRecovery)
	}
	return &SecondFactorChallenge{Token: token, Factors: factors, ExpiresAt: p.ExpiresAt}
}

// BeginSecondFactorPasskey starts a WebAuthn assertion restricted to the
// passkeys of the pending account. It does not count as an attempt.
func (s *Service) BeginSecondFactorPasskey(ctx context.Context, rp RelyingParty, token string) (Ceremony, error) {
	p, err := storage.GetPendingLogin(ctx, s.db.R, auth.HashToken(token), pendingLoginMaxAttempts, s.now())
	if err != nil {
		return Ceremony{}, ErrSecondFactorExpired
	}
	wa, err := s.webAuthn(rp)
	if err != nil {
		return Ceremony{}, err
	}
	u, err := s.loadWAUser(ctx, s.db.R, p.UserID)
	if err != nil {
		return Ceremony{}, err
	}
	if len(u.creds) == 0 {
		return Ceremony{}, ErrSecondFactorFailed
	}
	assertion, sd, err := wa.BeginLogin(u, webauthn.WithUserVerification(protocol.VerificationPreferred))
	if err != nil {
		return Ceremony{}, err
	}
	return s.storeCeremony(ctx, p.UserID, "second-factor", sd, assertion.Response)
}

// SecondFactorInput is the second step of a password sign-in.
type SecondFactorInput struct {
	Token      string
	Method     string // FactorTOTP, FactorPasskey or FactorRecovery
	Code       string // TOTP or recovery code
	CeremonyID string // passkey
	Credential json.RawMessage
}

// FinishSecondFactor checks the second factor and creates the session.
// Every call counts as an attempt; after five the pending sign-in is
// used up.
func (s *Service) FinishSecondFactor(ctx context.Context, rp RelyingParty, in SecondFactorInput) (NewSession, error) {
	now := s.now()
	hash := auth.HashToken(in.Token)
	p, err := storage.CountPendingAttempt(ctx, s.db.W, hash, pendingLoginMaxAttempts, now)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return NewSession{}, ErrSecondFactorExpired
		}
		return NewSession{}, err
	}
	u, err := storage.GetUser(ctx, s.db.R, p.UserID)
	if err != nil || u.Disabled {
		_ = storage.DeletePendingLogin(ctx, s.db.W, hash)
		return NewSession{}, ErrSecondFactorExpired
	}
	switch in.Method {
	case FactorTOTP:
		err = s.checkTOTP(ctx, u.ID, in.Code)
	case FactorRecovery:
		err = storage.UseRecoveryCode(ctx, s.db.W, u.ID, hashRecoveryCode(in.Code), now)
		if errors.Is(err, storage.ErrNotFound) {
			err = ErrSecondFactorFailed
		}
	case FactorPasskey:
		err = s.checkSecondFactorPasskey(ctx, rp, u.ID, in.CeremonyID, in.Credential)
	default:
		return NewSession{}, invalid("/method", "unknown method")
	}
	if errors.Is(err, ErrSecondFactorFailed) {
		_ = storage.InsertAudit(ctx, s.db.W, storage.AuditEvent{ActorUserID: u.ID, Action: "login.failed", TargetType: "user",
			TargetID: u.ID, Result: "failure", Details: map[string]any{"method": "password", "secondFactor": in.Method}, CreatedAt: now})
		return NewSession{}, ErrSecondFactorFailed
	}
	if err != nil {
		return NewSession{}, err
	}
	// The pending sign-in completes only once, even under concurrent calls.
	if err := storage.DeletePendingLogin(ctx, s.db.W, hash); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return NewSession{}, ErrSecondFactorExpired
		}
		return NewSession{}, err
	}
	if in.Method == FactorRecovery {
		_ = storage.InsertAudit(ctx, s.db.W, storage.AuditEvent{ActorUserID: u.ID, Action: "recovery_code.used", TargetType: "user",
			TargetID: u.ID, CreatedAt: now})
		s.securityMail(ctx, u.ID, notify.SecurityRecoveryLogin)
	}
	return s.startSessionWith(ctx, u, "password", p.UserAgent, map[string]any{"secondFactor": in.Method})
}

// checkTOTP verifies a code against the confirmed device and stores the
// used step, so the code cannot be used again. A code that does not
// match returns ErrSecondFactorFailed.
func (s *Service) checkTOTP(ctx context.Context, userID, code string) error {
	sealer, err := s.sealer()
	if err != nil {
		return err
	}
	c, err := storage.GetTOTP(ctx, s.db.R, userID)
	if errors.Is(err, storage.ErrNotFound) || (err == nil && c.ConfirmedAt == nil) {
		return ErrSecondFactorFailed
	}
	if err != nil {
		return err
	}
	secret, err := sealer.Open(c.Secret, userID)
	if err != nil {
		s.log.ErrorContext(ctx, "totp secret cannot be decrypted; was GOMNOM_TOTP_KEY changed?", "user", userID)
		return ErrSecondFactorFailed
	}
	step, ok := auth.VerifyTOTP(secret, code, s.now(), c.LastStep)
	if !ok {
		return ErrSecondFactorFailed
	}
	err = storage.UseTOTPStep(ctx, s.db.W, userID, step)
	if errors.Is(err, storage.ErrNotFound) {
		return ErrSecondFactorFailed // a concurrent request used this step
	}
	return err
}

// checkSecondFactorPasskey verifies an assertion of one of the account's
// passkeys; a failed one returns ErrSecondFactorFailed.
func (s *Service) checkSecondFactorPasskey(ctx context.Context, rp RelyingParty, userID, ceremonyID string, credential json.RawMessage) error {
	c, err := storage.TakeCeremony(ctx, s.db.W, ceremonyID, "second-factor", s.now())
	if errors.Is(err, storage.ErrNotFound) || (err == nil && c.UserID != userID) {
		return ErrSecondFactorFailed
	}
	if err != nil {
		return err
	}
	var sd webauthn.SessionData
	if err := json.Unmarshal([]byte(c.Session), &sd); err != nil {
		return err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(credential)
	if err != nil {
		return errors.Join(ErrSecondFactorFailed, err)
	}
	wa, err := s.webAuthn(rp)
	if err != nil {
		return err
	}
	u, err := s.loadWAUser(ctx, s.db.R, userID)
	if err != nil {
		return err
	}
	cred, err := wa.ValidateLogin(u, sd, parsed)
	if err != nil {
		return errors.Join(ErrSecondFactorFailed, err)
	}
	if cred.Authenticator.CloneWarning {
		return ErrSecondFactorFailed
	}
	credID := base64.RawURLEncoding.EncodeToString(cred.ID)
	blob, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	for _, r := range u.rows {
		if r.CredentialID == credID {
			if err := storage.UpdatePasskeyAfterLogin(ctx, s.db.W, r.ID, string(blob), s.now()); err != nil {
				return err
			}
		}
	}
	return nil
}

// PurgeExpiredPendingLogins removes stale pending sign-ins.
func (s *Service) PurgeExpiredPendingLogins(ctx context.Context) (int64, error) {
	return storage.PurgeExpiredPendingLogins(ctx, s.db.W, s.now())
}

// PendingLoginEmail returns the e-mail address of a valid pending sign-in,
// so the HTTP layer can apply the per-account rate limit of the password
// sign-in to the second step as well.
func (s *Service) PendingLoginEmail(ctx context.Context, token string) (string, bool) {
	p, err := storage.GetPendingLogin(ctx, s.db.R, auth.HashToken(token), pendingLoginMaxAttempts, s.now())
	if err != nil {
		return "", false
	}
	u, err := storage.GetUser(ctx, s.db.R, p.UserID)
	if err != nil {
		return "", false
	}
	return u.Email, true
}
