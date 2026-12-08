// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"time"
)

// TOTPCredential is a stored TOTP device (ADR 0016).
type TOTPCredential struct {
	UserID      string
	Secret      string // sealed
	LastStep    int64
	CreatedAt   time.Time
	ConfirmedAt *time.Time // nil while the setup is not confirmed
}

// GetTOTP loads the TOTP device of a user, confirmed or not.
func GetTOTP(ctx context.Context, q Querier, userID string) (TOTPCredential, error) {
	var c TOTPCredential
	var created int64
	var confirmed sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT user_id, secret, last_step, created_at, confirmed_at FROM totp_credentials WHERE user_id = ?`, userID).
		Scan(&c.UserID, &c.Secret, &c.LastStep, &created, &confirmed)
	if err != nil {
		return c, notFound(err)
	}
	c.CreatedAt = fromMS(created)
	if confirmed.Valid {
		t := fromMS(confirmed.Int64)
		c.ConfirmedAt = &t
	}
	return c, nil
}

// HasConfirmedTOTP reports whether the user has a confirmed TOTP device.
func HasConfirmedTOTP(ctx context.Context, q Querier, userID string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM totp_credentials WHERE user_id = ? AND confirmed_at IS NOT NULL`, userID).Scan(&n)
	return n > 0, err
}

// StartTOTPSetup stores a new unconfirmed secret. An unconfirmed setup is
// replaced; a confirmed device returns ErrConflict.
func StartTOTPSetup(ctx context.Context, q Querier, userID, secret string, now time.Time) error {
	r, err := q.ExecContext(ctx, `INSERT INTO totp_credentials (user_id, secret, last_step, created_at, confirmed_at) VALUES (?, ?, 0, ?, NULL)
		ON CONFLICT (user_id) DO UPDATE SET secret = excluded.secret, last_step = 0, created_at = excluded.created_at
		WHERE totp_credentials.confirmed_at IS NULL`, userID, secret, ms(now))
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrConflict
	}
	return nil
}

// ConfirmTOTP marks the setup as confirmed and stores the used step.
func ConfirmTOTP(ctx context.Context, q Querier, userID string, step int64, now time.Time) error {
	r, err := q.ExecContext(ctx, `UPDATE totp_credentials SET confirmed_at = ?, last_step = ? WHERE user_id = ? AND confirmed_at IS NULL`,
		ms(now), step, userID)
	return affected(r, err)
}

// UseTOTPStep records an accepted step. It only succeeds if the step is
// newer than the last one, so two concurrent requests cannot both use the
// same code.
func UseTOTPStep(ctx context.Context, q Querier, userID string, step int64) error {
	r, err := q.ExecContext(ctx, `UPDATE totp_credentials SET last_step = ? WHERE user_id = ? AND last_step < ?`, step, userID, step)
	return affected(r, err)
}

// DeleteTOTP removes the TOTP device (confirmed or not).
func DeleteTOTP(ctx context.Context, q Querier, userID string) error {
	r, err := q.ExecContext(ctx, `DELETE FROM totp_credentials WHERE user_id = ?`, userID)
	return affected(r, err)
}

// ListConfirmedTOTP returns all confirmed devices (for the startup key check).
func ListConfirmedTOTP(ctx context.Context, q Querier) ([]TOTPCredential, error) {
	rows, err := q.QueryContext(ctx, `SELECT user_id, secret FROM totp_credentials WHERE confirmed_at IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TOTPCredential
	for rows.Next() {
		var c TOTPCredential
		if err := rows.Scan(&c.UserID, &c.Secret); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// PendingLogin is a sign-in waiting for the second factor.
type PendingLogin struct {
	TokenHash string
	UserID    string
	UserAgent string
	Attempts  int
	CreatedAt time.Time
	ExpiresAt time.Time
}

// InsertPendingLogin stores a pending sign-in.
func InsertPendingLogin(ctx context.Context, q Querier, p PendingLogin) error {
	_, err := q.ExecContext(ctx, `INSERT INTO pending_logins (token_hash, user_id, user_agent, attempts, created_at, expires_at) VALUES (?, ?, ?, 0, ?, ?)`,
		p.TokenHash, p.UserID, p.UserAgent, ms(p.CreatedAt), ms(p.ExpiresAt))
	return err
}

// CountPendingAttempt loads a valid pending sign-in and counts one
// attempt in the same statement. Expired ones, and ones that already had
// max attempts, are ErrNotFound.
func CountPendingAttempt(ctx context.Context, q Querier, tokenHash string, maxAttempts int, now time.Time) (PendingLogin, error) {
	var p PendingLogin
	var created, expires int64
	err := q.QueryRowContext(ctx, `UPDATE pending_logins SET attempts = attempts + 1
		WHERE token_hash = ? AND expires_at > ? AND attempts < ?
		RETURNING token_hash, user_id, user_agent, attempts, created_at, expires_at`, tokenHash, ms(now), maxAttempts).
		Scan(&p.TokenHash, &p.UserID, &p.UserAgent, &p.Attempts, &created, &expires)
	if err != nil {
		return p, notFound(err)
	}
	p.CreatedAt, p.ExpiresAt = fromMS(created), fromMS(expires)
	return p, nil
}

// GetPendingLogin loads a valid pending sign-in without counting.
func GetPendingLogin(ctx context.Context, q Querier, tokenHash string, maxAttempts int, now time.Time) (PendingLogin, error) {
	var p PendingLogin
	var created, expires int64
	err := q.QueryRowContext(ctx, `SELECT token_hash, user_id, user_agent, attempts, created_at, expires_at FROM pending_logins
		WHERE token_hash = ? AND expires_at > ? AND attempts < ?`, tokenHash, ms(now), maxAttempts).
		Scan(&p.TokenHash, &p.UserID, &p.UserAgent, &p.Attempts, &created, &expires)
	if err != nil {
		return p, notFound(err)
	}
	p.CreatedAt, p.ExpiresAt = fromMS(created), fromMS(expires)
	return p, nil
}

// DeletePendingLogin removes a pending sign-in; it reports ErrNotFound if
// it was already used, so it can complete only once.
func DeletePendingLogin(ctx context.Context, q Querier, tokenHash string) error {
	r, err := q.ExecContext(ctx, `DELETE FROM pending_logins WHERE token_hash = ?`, tokenHash)
	return affected(r, err)
}

// DeleteUserPendingLogins removes all pending sign-ins of a user.
func DeleteUserPendingLogins(ctx context.Context, q Querier, userID string) error {
	_, err := q.ExecContext(ctx, `DELETE FROM pending_logins WHERE user_id = ?`, userID)
	return err
}

// PurgeExpiredPendingLogins deletes expired pending sign-ins.
func PurgeExpiredPendingLogins(ctx context.Context, q Querier, now time.Time) (int64, error) {
	r, err := q.ExecContext(ctx, `DELETE FROM pending_logins WHERE expires_at <= ?`, ms(now))
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// ManagesAnyHousehold reports whether the user is owner or admin anywhere.
func ManagesAnyHousehold(ctx context.Context, q Querier, userID string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM memberships WHERE user_id = ? AND role IN ('owner', 'admin')`, userID).Scan(&n)
	return n > 0, err
}

// HasPassword reports whether the user has a password.
func HasPassword(ctx context.Context, q Querier, userID string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM password_credentials WHERE user_id = ?`, userID).Scan(&n)
	return n > 0, err
}
