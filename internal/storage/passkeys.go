// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"time"
)

// PasskeyRow is a stored WebAuthn credential.
type PasskeyRow struct {
	ID           string
	UserID       string
	CredentialID string // base64url
	Name         string
	Credential   string // JSON
	CreatedAt    time.Time
	LastUsedAt   *time.Time
}

const passkeyCols = `id, user_id, credential_id, name, credential, created_at, last_used_at`

func scanPasskey(row interface{ Scan(...any) error }) (PasskeyRow, error) {
	var p PasskeyRow
	var c int64
	var used sql.NullInt64
	if err := row.Scan(&p.ID, &p.UserID, &p.CredentialID, &p.Name, &p.Credential, &c, &used); err != nil {
		return p, notFound(err)
	}
	p.CreatedAt = fromMS(c)
	if used.Valid {
		t := fromMS(used.Int64)
		p.LastUsedAt = &t
	}
	return p, nil
}

// InsertPasskey stores a credential; a known credential ID returns ErrConflict.
func InsertPasskey(ctx context.Context, q Querier, p PasskeyRow) error {
	_, err := q.ExecContext(ctx, `INSERT INTO webauthn_credentials (`+passkeyCols+`) VALUES (?, ?, ?, ?, ?, ?, NULL)`,
		p.ID, p.UserID, p.CredentialID, p.Name, p.Credential, ms(p.CreatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// ListPasskeys returns a user's credentials, newest first.
func ListPasskeys(ctx context.Context, q Querier, userID string) ([]PasskeyRow, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+passkeyCols+` FROM webauthn_credentials WHERE user_id = ? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PasskeyRow{}
	for rows.Next() {
		p, err := scanPasskey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPasskey loads one credential of a user.
func GetPasskey(ctx context.Context, q Querier, userID, id string) (PasskeyRow, error) {
	return scanPasskey(q.QueryRowContext(ctx, `SELECT `+passkeyCols+` FROM webauthn_credentials WHERE user_id = ? AND id = ?`, userID, id))
}

// UpdatePasskeyAfterLogin stores the new counter/flags and the use time.
func UpdatePasskeyAfterLogin(ctx context.Context, q Querier, id, credential string, now time.Time) error {
	r, err := q.ExecContext(ctx, `UPDATE webauthn_credentials SET credential = ?, last_used_at = ? WHERE id = ?`, credential, ms(now), id)
	return affected(r, err)
}

// RenamePasskey changes the label of a user's credential.
func RenamePasskey(ctx context.Context, q Querier, userID, id, name string) error {
	r, err := q.ExecContext(ctx, `UPDATE webauthn_credentials SET name = ? WHERE user_id = ? AND id = ?`, name, userID, id)
	return affected(r, err)
}

// DeletePasskey removes a user's credential.
func DeletePasskey(ctx context.Context, q Querier, userID, id string) error {
	r, err := q.ExecContext(ctx, `DELETE FROM webauthn_credentials WHERE user_id = ? AND id = ?`, userID, id)
	return affected(r, err)
}

// Ceremony is the server-side state of a WebAuthn ceremony.
type Ceremony struct {
	ID        string
	UserID    string // empty for discoverable sign-in
	Kind      string
	Session   string // JSON
	ExpiresAt time.Time
}

// InsertCeremony stores a new ceremony.
func InsertCeremony(ctx context.Context, q Querier, c Ceremony) error {
	var user any
	if c.UserID != "" {
		user = c.UserID
	}
	_, err := q.ExecContext(ctx, `INSERT INTO webauthn_ceremonies (id, user_id, kind, session, expires_at) VALUES (?, ?, ?, ?, ?)`,
		c.ID, user, c.Kind, c.Session, ms(c.ExpiresAt))
	return err
}

// TakeCeremony loads and deletes a ceremony in one step, so it can only be
// completed once. Expired ceremonies are reported as ErrNotFound.
func TakeCeremony(ctx context.Context, q Querier, id, kind string, now time.Time) (Ceremony, error) {
	var c Ceremony
	var user sql.NullString
	var exp int64
	err := q.QueryRowContext(ctx, `DELETE FROM webauthn_ceremonies WHERE id = ? AND kind = ? RETURNING id, user_id, kind, session, expires_at`, id, kind).
		Scan(&c.ID, &user, &c.Kind, &c.Session, &exp)
	if err != nil {
		return c, notFound(err)
	}
	c.UserID, c.ExpiresAt = user.String, fromMS(exp)
	if !now.Before(c.ExpiresAt) {
		return c, ErrNotFound
	}
	return c, nil
}

// PurgeExpiredCeremonies deletes expired ceremonies.
func PurgeExpiredCeremonies(ctx context.Context, q Querier, now time.Time) (int64, error) {
	r, err := q.ExecContext(ctx, `DELETE FROM webauthn_ceremonies WHERE expires_at <= ?`, ms(now))
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// ReplaceRecoveryCodes deletes all codes of a user and stores new hashes.
func ReplaceRecoveryCodes(ctx context.Context, q Querier, userID string, hashes []string, now time.Time) error {
	if _, err := q.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := q.ExecContext(ctx, `INSERT INTO recovery_codes (id, user_id, code_hash, created_at) VALUES (?, ?, ?, ?)`,
			NewID(), userID, h, ms(now)); err != nil {
			return err
		}
	}
	return nil
}

// UseRecoveryCode marks an unused code of a user as used. It returns
// ErrNotFound if the code does not exist, belongs to someone else or was used.
func UseRecoveryCode(ctx context.Context, q Querier, userID, hash string, now time.Time) error {
	r, err := q.ExecContext(ctx, `UPDATE recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`,
		ms(now), userID, hash)
	return affected(r, err)
}

// RecoveryCodeStatus returns the number of unused codes and when they were created.
func RecoveryCodeStatus(ctx context.Context, q Querier, userID string) (int, *time.Time, error) {
	var n int
	var created sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE used_at IS NULL), max(created_at) FROM recovery_codes WHERE user_id = ?`, userID).
		Scan(&n, &created)
	if err != nil {
		return 0, nil, err
	}
	if !created.Valid {
		return n, nil, nil
	}
	t := fromMS(created.Int64)
	return n, &t, nil
}

// SetSessionAuthenticated records a fresh (re)authentication of a session.
func SetSessionAuthenticated(ctx context.Context, q Querier, userID, sessionID string, now time.Time) error {
	r, err := q.ExecContext(ctx, `UPDATE sessions SET authenticated_at = ? WHERE id = ? AND user_id = ?`, ms(now), sessionID, userID)
	return affected(r, err)
}
