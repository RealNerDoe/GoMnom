// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// ErrNotFound is returned when a row does not exist (or is not visible).
var ErrNotFound = errors.New("not found")

// ErrConflict is returned on unique constraint or version conflicts.
var ErrConflict = errors.New("conflict")

// NewID returns a new time-ordered UUIDv7.
func NewID() string { return uuid.Must(uuid.NewV7()).String() }

// Querier is implemented by *sql.DB and *sql.Tx.
type Querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func ms(t time.Time) int64 { return t.UnixMilli() }

func fromMS(v int64) time.Time { return time.UnixMilli(v).UTC() }

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// User is an account.
type User struct {
	ID          string
	Email       string
	DisplayName string
	Locale      string
	NavTabs     []string // chosen main tabs in order; nil means the default
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Disabled    bool
}

const userCols = `id, email, display_name, locale, nav_tabs, created_at, updated_at, disabled_at`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	var created, updated int64
	var disabled sql.NullInt64
	var tabs string
	if err := row.Scan(&u.ID, &u.Email, &u.DisplayName, &u.Locale, &tabs, &created, &updated, &disabled); err != nil {
		return u, notFound(err)
	}
	if tabs != "" {
		u.NavTabs = strings.Split(tabs, ",")
	}
	u.CreatedAt, u.UpdatedAt, u.Disabled = fromMS(created), fromMS(updated), disabled.Valid
	return u, nil
}

// InsertUser creates a user. A duplicate e-mail returns ErrConflict.
func InsertUser(ctx context.Context, q Querier, u User) error {
	_, err := q.ExecContext(ctx, `INSERT INTO users (id, email, display_name, locale, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)`, u.ID, u.Email, u.DisplayName, u.Locale, ms(u.CreatedAt), ms(u.UpdatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// GetUser loads a user by ID.
func GetUser(ctx context.Context, q Querier, id string) (User, error) {
	return scanUser(q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

// GetUserByEmail loads a user by normalized e-mail.
func GetUserByEmail(ctx context.Context, q Querier, email string) (User, error) {
	return scanUser(q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email = ?`, email))
}

// UpdateUserProfile changes display name, locale and main tabs.
func UpdateUserProfile(ctx context.Context, q Querier, id, displayName, locale string, navTabs []string, now time.Time) error {
	r, err := q.ExecContext(ctx, `UPDATE users SET display_name = ?, locale = ?, nav_tabs = ?, updated_at = ? WHERE id = ?`,
		displayName, locale, strings.Join(navTabs, ","), ms(now), id)
	return affected(r, err)
}

// SetPasswordHash stores or replaces a user's password hash.
func SetPasswordHash(ctx context.Context, q Querier, userID, hash string, now time.Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO password_credentials (user_id, hash, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET hash = excluded.hash, updated_at = excluded.updated_at`, userID, hash, ms(now))
	return err
}

// GetPasswordHash returns the stored hash or ErrNotFound.
func GetPasswordHash(ctx context.Context, q Querier, userID string) (string, error) {
	var h string
	err := q.QueryRowContext(ctx, `SELECT hash FROM password_credentials WHERE user_id = ?`, userID).Scan(&h)
	return h, notFound(err)
}

// Session is a browser session.
type Session struct {
	ID                string
	TokenHash         string
	UserID            string
	CSRFToken         string
	Method            string
	UserAgent         string
	CreatedAt         time.Time
	LastSeenAt        time.Time
	AuthenticatedAt   time.Time
	ExpiresAt         time.Time
	AbsoluteExpiresAt time.Time
}

const sessionCols = `id, token_hash, user_id, csrf_token, method, user_agent, created_at, last_seen_at, authenticated_at, expires_at, absolute_expires_at`

func scanSession(row interface{ Scan(...any) error }) (Session, error) {
	var s Session
	var c, l, a, e, ae int64
	if err := row.Scan(&s.ID, &s.TokenHash, &s.UserID, &s.CSRFToken, &s.Method, &s.UserAgent, &c, &l, &a, &e, &ae); err != nil {
		return s, notFound(err)
	}
	s.CreatedAt, s.LastSeenAt, s.AuthenticatedAt, s.ExpiresAt, s.AbsoluteExpiresAt = fromMS(c), fromMS(l), fromMS(a), fromMS(e), fromMS(ae)
	return s, nil
}

// InsertSession stores a new session.
func InsertSession(ctx context.Context, q Querier, s Session) error {
	_, err := q.ExecContext(ctx, `INSERT INTO sessions (`+sessionCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.TokenHash, s.UserID, s.CSRFToken, s.Method, s.UserAgent,
		ms(s.CreatedAt), ms(s.LastSeenAt), ms(s.AuthenticatedAt), ms(s.ExpiresAt), ms(s.AbsoluteExpiresAt))
	return err
}

// GetSessionByTokenHash loads a session that has not expired at now.
func GetSessionByTokenHash(ctx context.Context, q Querier, tokenHash string, now time.Time) (Session, error) {
	return scanSession(q.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM sessions
		WHERE token_hash = ? AND expires_at > ? AND absolute_expires_at > ?`, tokenHash, ms(now), ms(now)))
}

// TouchSession extends the idle expiry (capped by the absolute expiry).
func TouchSession(ctx context.Context, q Querier, id string, now, expires time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ?, expires_at = min(?, absolute_expires_at) WHERE id = ?`,
		ms(now), ms(expires), id)
	return err
}

// ListUserSessions returns the active sessions of a user, newest first.
func ListUserSessions(ctx context.Context, q Querier, userID string, now time.Time) ([]Session, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+sessionCols+` FROM sessions
		WHERE user_id = ? AND expires_at > ? AND absolute_expires_at > ? ORDER BY last_seen_at DESC`, userID, ms(now), ms(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeleteSession removes one session of a user.
func DeleteSession(ctx context.Context, q Querier, userID, id string) error {
	r, err := q.ExecContext(ctx, `DELETE FROM sessions WHERE id = ? AND user_id = ?`, id, userID)
	return affected(r, err)
}

// DeleteUserSessions removes all sessions of a user except keepID.
func DeleteUserSessions(ctx context.Context, q Querier, userID, keepID string) (int64, error) {
	r, err := q.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id <> ?`, userID, keepID)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// PurgeExpiredSessions deletes expired sessions.
func PurgeExpiredSessions(ctx context.Context, q Querier, now time.Time) (int64, error) {
	r, err := q.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ? OR absolute_expires_at <= ?`, ms(now), ms(now))
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

func affected(r sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && (se.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE || se.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY)
}
