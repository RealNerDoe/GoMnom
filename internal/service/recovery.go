// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/notify"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// RecoveryCodeCount is how many codes are issued at once.
const RecoveryCodeCount = 10

// Crockford's Base32 alphabet: no I, L, O or U; when typing, O is read as
// 0 and I/L as 1 (see normalizeRecoveryCode).
var recoveryEncoding = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

func errMismatch() error { return auth.ErrMismatch }

// newRecoveryCode returns 80 random bits as XXXX-XXXX-XXXX-XXXX.
func newRecoveryCode() string {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	s := recoveryEncoding.EncodeToString(b) // 16 characters
	return s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16]
}

// normalizeRecoveryCode removes separators and case so users can type the
// code loosely.
func normalizeRecoveryCode(code string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(code) {
		switch r {
		case '-', ' ', '\t':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// hashRecoveryCode is a plain SHA-256: with 80 bits of entropy per code an
// offline search is infeasible, and online guessing is rate limited.
func hashRecoveryCode(code string) string {
	sum := sha256.Sum256([]byte("gomnom-recovery:" + normalizeRecoveryCode(code)))
	return hex.EncodeToString(sum[:])
}

// CreateRecoveryCodes replaces all recovery codes of the user and returns
// the new ones (shown once).
func (s *Service) CreateRecoveryCodes(ctx context.Context, sess storage.Session) ([]string, error) {
	if err := s.RequireRecentAuth(sess); err != nil {
		return nil, err
	}
	codes := make([]string, RecoveryCodeCount)
	hashes := make([]string, RecoveryCodeCount)
	for i := range codes {
		codes[i] = newRecoveryCode()
		hashes[i] = hashRecoveryCode(codes[i])
	}
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := storage.ReplaceRecoveryCodes(ctx, tx, sess.UserID, hashes, now); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{ActorUserID: sess.UserID, Action: "recovery_codes.created",
			TargetType: "user", TargetID: sess.UserID, CreatedAt: now})
	})
	if err == nil {
		s.securityMail(ctx, sess.UserID, notify.SecurityRecoveryCodes)
	}
	return codes, err
}

// RecoveryStatus returns the number of unused codes and their creation time.
func (s *Service) RecoveryStatus(ctx context.Context, userID string) (int, *time.Time, error) {
	return storage.RecoveryCodeStatus(ctx, s.db.R, userID)
}

// RecoveryLogin signs in with e-mail and a one-time recovery code.
func (s *Service) RecoveryLogin(ctx context.Context, email, code, userAgent string) (NewSession, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return NewSession{}, ErrInvalidCredentials
	}
	u, err := storage.GetUserByEmail(ctx, s.db.R, email)
	if errors.Is(err, storage.ErrNotFound) {
		return NewSession{}, ErrInvalidCredentials
	}
	if err != nil {
		return NewSession{}, err
	}
	if u.Disabled {
		return NewSession{}, ErrInvalidCredentials
	}
	now := s.now()
	err = storage.UseRecoveryCode(ctx, s.db.W, u.ID, hashRecoveryCode(code), now)
	if errors.Is(err, storage.ErrNotFound) {
		return NewSession{}, s.loginFailed(ctx, u.ID)
	}
	if err != nil {
		return NewSession{}, err
	}
	_ = storage.InsertAudit(ctx, s.db.W, storage.AuditEvent{ActorUserID: u.ID, Action: "recovery_code.used", TargetType: "user",
		TargetID: u.ID, CreatedAt: now})
	s.securityMail(ctx, u.ID, notify.SecurityRecoveryLogin)
	return s.startSession(ctx, u, "recovery", userAgent)
}
