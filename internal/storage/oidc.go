// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"time"
)

// OIDCIdentity links an account to an external identity.
type OIDCIdentity struct {
	ID         string
	UserID     string
	Issuer     string
	Subject    string
	Email      string
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

// OIDCState is a pending authorization request.
type OIDCState struct {
	ID        string
	Mode      string
	UserID    string
	Nonce     string
	Verifier  string
	NextPath  string
	ExpiresAt time.Time
}

// InsertOIDCState stores a pending request.
func InsertOIDCState(ctx context.Context, q Querier, s OIDCState) error {
	var user any
	if s.UserID != "" {
		user = s.UserID
	}
	_, err := q.ExecContext(ctx, `INSERT INTO oidc_states (id, mode, user_id, nonce, verifier, next_path, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.Mode, user, s.Nonce, s.Verifier, s.NextPath, ms(s.ExpiresAt))
	return err
}

// TakeOIDCState loads and deletes a pending request (single use).
func TakeOIDCState(ctx context.Context, q Querier, id string, now time.Time) (OIDCState, error) {
	var s OIDCState
	var user sql.NullString
	var exp int64
	err := q.QueryRowContext(ctx, `DELETE FROM oidc_states WHERE id = ? RETURNING id, mode, user_id, nonce, verifier, next_path, expires_at`, id).
		Scan(&s.ID, &s.Mode, &user, &s.Nonce, &s.Verifier, &s.NextPath, &exp)
	if err != nil {
		return s, notFound(err)
	}
	s.UserID, s.ExpiresAt = user.String, fromMS(exp)
	if !now.Before(s.ExpiresAt) {
		return s, ErrNotFound
	}
	return s, nil
}

// PurgeExpiredOIDCStates removes abandoned requests.
func PurgeExpiredOIDCStates(ctx context.Context, q Querier, now time.Time) error {
	_, err := q.ExecContext(ctx, `DELETE FROM oidc_states WHERE expires_at <= ?`, ms(now))
	return err
}

const oidcIdentityCols = `id, user_id, issuer, subject, email, created_at, last_used_at`

func scanOIDCIdentity(row interface{ Scan(...any) error }) (OIDCIdentity, error) {
	var i OIDCIdentity
	var c int64
	var used sql.NullInt64
	if err := row.Scan(&i.ID, &i.UserID, &i.Issuer, &i.Subject, &i.Email, &c, &used); err != nil {
		return i, notFound(err)
	}
	i.CreatedAt, i.LastUsedAt = fromMS(c), optTime(used)
	return i, nil
}

// InsertOIDCIdentity links an identity; an identity linked elsewhere returns ErrConflict.
func InsertOIDCIdentity(ctx context.Context, q Querier, i OIDCIdentity) error {
	_, err := q.ExecContext(ctx, `INSERT INTO oidc_identities (id, user_id, issuer, subject, email, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		i.ID, i.UserID, i.Issuer, i.Subject, i.Email, ms(i.CreatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// GetOIDCIdentity finds the account linked to an external identity.
func GetOIDCIdentity(ctx context.Context, q Querier, issuer, subject string) (OIDCIdentity, error) {
	return scanOIDCIdentity(q.QueryRowContext(ctx, `SELECT `+oidcIdentityCols+` FROM oidc_identities WHERE issuer = ? AND subject = ?`, issuer, subject))
}

// ListOIDCIdentities returns the identities linked to a user.
func ListOIDCIdentities(ctx context.Context, q Querier, userID string) ([]OIDCIdentity, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+oidcIdentityCols+` FROM oidc_identities WHERE user_id = ? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OIDCIdentity{}
	for rows.Next() {
		i, err := scanOIDCIdentity(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// TouchOIDCIdentity records a sign-in and refreshes the display e-mail.
func TouchOIDCIdentity(ctx context.Context, q Querier, id, email string, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE oidc_identities SET last_used_at = ?, email = ? WHERE id = ?`, ms(now), email, id)
	return err
}

// DeleteOIDCIdentity unlinks an identity of a user.
func DeleteOIDCIdentity(ctx context.Context, q Querier, userID, id string) error {
	r, err := q.ExecContext(ctx, `DELETE FROM oidc_identities WHERE id = ? AND user_id = ?`, id, userID)
	return affected(r, err)
}

// CountSignInMethods returns how many ways a user can sign in (password,
// passkeys, linked identities), for "last credential" protection.
func CountSignInMethods(ctx context.Context, q Querier, userID string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM password_credentials WHERE user_id = ?1) +
		(SELECT count(*) FROM webauthn_credentials WHERE user_id = ?1) +
		(SELECT count(*) FROM oidc_identities WHERE user_id = ?1)`, userID).Scan(&n)
	return n, err
}
