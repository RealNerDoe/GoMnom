// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// InsertOutboxOnce adds an event unless one with the dedupe key exists;
// it reports whether it was added.
func InsertOutboxOnce(ctx context.Context, q Querier, householdID, kind, dedupe string, payload any, now time.Time) (bool, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return false, err
	}
	res, err := q.ExecContext(ctx, `INSERT INTO outbox (household_id, kind, payload, created_at, dedupe_key) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (dedupe_key) WHERE dedupe_key IS NOT NULL DO NOTHING`, householdID, kind, string(b), ms(now), dedupe)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// OutboxEvent is an undelivered outbox row.
type OutboxEvent struct {
	ID          int64
	HouseholdID string
	Kind        string
	Payload     json.RawMessage
	CreatedAt   time.Time
}

// PendingOutbox returns the oldest events not yet fanned out.
func PendingOutbox(ctx context.Context, q Querier, limit int) ([]OutboxEvent, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, household_id, kind, payload, created_at FROM outbox WHERE delivered_at IS NULL ORDER BY id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboxEvent
	for rows.Next() {
		var e OutboxEvent
		var payload string
		var c int64
		if err := rows.Scan(&e.ID, &e.HouseholdID, &e.Kind, &payload, &c); err != nil {
			return nil, err
		}
		e.Payload, e.CreatedAt = json.RawMessage(payload), fromMS(c)
		out = append(out, e)
	}
	return out, rows.Err()
}

// MarkOutboxDelivered records that an event was fanned out; false if
// someone else did it first.
func MarkOutboxDelivered(ctx context.Context, q Querier, id int64, now time.Time) (bool, error) {
	res, err := q.ExecContext(ctx, `UPDATE outbox SET delivered_at = ? WHERE id = ? AND delivered_at IS NULL`, ms(now), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// Notification states.
const (
	NotifyPending  = "pending"
	NotifySent     = "sent"
	NotifyFailed   = "failed"
	NotifyCanceled = "canceled"
)

// Notification is one delivery to one target.
type Notification struct {
	ID            string
	OutboxID      int64 // 0 for test messages
	HouseholdID   string
	UserID        string
	Channel       string // push or email
	Target        string
	Event         string
	DedupeKey     string
	Title         string
	Body          string
	Path          string
	Status        string
	Attempts      int
	NextAttemptAt time.Time
	Deferred      bool
	LastError     string
	CreatedAt     time.Time
	SentAt        *time.Time
}

const notificationCols = `id, COALESCE(outbox_id, 0), COALESCE(household_id, ''), user_id, channel, target, event, dedupe_key, title, body, path,
	status, attempts, next_attempt_at, deferred, last_error, created_at, sent_at`

func scanNotification(row interface{ Scan(...any) error }) (Notification, error) {
	var n Notification
	var next, c int64
	var deferred int
	var sent sql.NullInt64
	if err := row.Scan(&n.ID, &n.OutboxID, &n.HouseholdID, &n.UserID, &n.Channel, &n.Target, &n.Event, &n.DedupeKey, &n.Title, &n.Body,
		&n.Path, &n.Status, &n.Attempts, &next, &deferred, &n.LastError, &c, &sent); err != nil {
		return n, notFound(err)
	}
	n.NextAttemptAt, n.CreatedAt, n.SentAt, n.Deferred = fromMS(next), fromMS(c), optTime(sent), deferred == 1
	return n, nil
}

func scanNotifications(rows *sql.Rows, err error) ([]Notification, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Notification
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// InsertNotification adds a delivery unless its dedupe key exists.
func InsertNotification(ctx context.Context, q Querier, n Notification) (bool, error) {
	var outbox, hh any
	if n.OutboxID != 0 {
		outbox = n.OutboxID
	}
	if n.HouseholdID != "" {
		hh = n.HouseholdID
	}
	deferred := 0
	if n.Deferred {
		deferred = 1
	}
	res, err := q.ExecContext(ctx, `INSERT INTO notifications (id, outbox_id, household_id, user_id, channel, target, event, dedupe_key, title,
		body, path, status, next_attempt_at, deferred, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?, ?)
		ON CONFLICT (dedupe_key) DO NOTHING`,
		n.ID, outbox, hh, n.UserID, n.Channel, n.Target, n.Event, n.DedupeKey, n.Title, n.Body, n.Path, ms(n.NextAttemptAt), deferred, ms(n.CreatedAt))
	if err != nil {
		return false, err
	}
	c, _ := res.RowsAffected()
	return c == 1, nil
}

// DueNotifications returns pending deliveries whose time has come.
func DueNotifications(ctx context.Context, q Querier, now time.Time, limit int) ([]Notification, error) {
	return scanNotifications(q.QueryContext(ctx, `SELECT `+notificationCols+` FROM notifications
		WHERE status = 'pending' AND next_attempt_at <= ? ORDER BY next_attempt_at, id LIMIT ?`, ms(now), limit))
}

// NextNotification returns when the next pending delivery is due; zero
// if none.
func NextNotification(ctx context.Context, q Querier) (time.Time, error) {
	var v sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT min(next_attempt_at) FROM notifications WHERE status = 'pending'`).Scan(&v)
	if err != nil || !v.Valid {
		return time.Time{}, err
	}
	return fromMS(v.Int64), nil
}

// ClaimNotification takes a due delivery for one attempt: the attempt is
// counted and the row hidden until "until", so a crash retries it later
// and two workers never send it at the same time.
func ClaimNotification(ctx context.Context, q Querier, n Notification, until, now time.Time) (bool, error) {
	res, err := q.ExecContext(ctx, `UPDATE notifications SET attempts = attempts + 1, next_attempt_at = ?
		WHERE id = ? AND status = 'pending' AND attempts = ? AND next_attempt_at <= ?`, ms(until), n.ID, n.Attempts, ms(now))
	if err != nil {
		return false, err
	}
	c, _ := res.RowsAffected()
	return c == 1, nil
}

// FinishNotification records the outcome of an attempt. A pending status
// with a next attempt schedules a retry.
func FinishNotification(ctx context.Context, q Querier, id, status, lastError string, next, now time.Time) error {
	var sent any
	if status == NotifySent {
		sent = ms(now)
	}
	_, err := q.ExecContext(ctx, `UPDATE notifications SET status = ?, last_error = ?, next_attempt_at = ?, deferred = 0, sent_at = ? WHERE id = ?`,
		status, lastError, ms(next), sent, id)
	return err
}

// CancelPushNotifications cancels pending deliveries to a removed
// subscription.
func CancelPushNotifications(ctx context.Context, q Querier, subscriptionID, reason string) error {
	_, err := q.ExecContext(ctx, `UPDATE notifications SET status = 'canceled', last_error = ? WHERE channel = 'push' AND target = ? AND status = 'pending'`,
		reason, subscriptionID)
	return err
}

// UserNotifications returns a member's latest deliveries.
func UserNotifications(ctx context.Context, q Querier, userID string, limit int) ([]Notification, error) {
	return scanNotifications(q.QueryContext(ctx, `SELECT `+notificationCols+` FROM notifications WHERE user_id = ?
		ORDER BY created_at DESC, id DESC LIMIT ?`, userID, limit))
}

// HouseholdNotifications returns deliveries created for an outbox event.
func OutboxNotifications(ctx context.Context, q Querier, outboxID int64) ([]Notification, error) {
	return scanNotifications(q.QueryContext(ctx, `SELECT `+notificationCols+` FROM notifications WHERE outbox_id = ? ORDER BY id`, outboxID))
}

// ---- push subscriptions --------------------------------------------------

// PushSubscription is a browser's push endpoint for one member.
type PushSubscription struct {
	ID            string
	UserID        string
	Endpoint      string
	P256dh        string
	Auth          string
	Label         string
	CreatedAt     time.Time
	LastSuccessAt *time.Time
	LastError     string
}

const pushCols = `id, user_id, endpoint, p256dh, auth, label, created_at, last_success_at, last_error`

func scanPush(row interface{ Scan(...any) error }) (PushSubscription, error) {
	var p PushSubscription
	var c int64
	var ok sql.NullInt64
	if err := row.Scan(&p.ID, &p.UserID, &p.Endpoint, &p.P256dh, &p.Auth, &p.Label, &c, &ok, &p.LastError); err != nil {
		return p, notFound(err)
	}
	p.CreatedAt, p.LastSuccessAt = fromMS(c), optTime(ok)
	return p, nil
}

// SavePushSubscription stores a subscription. An endpoint is one device:
// registering it again (also by another member signing in on the same
// browser) replaces the old row.
func SavePushSubscription(ctx context.Context, q Querier, p PushSubscription) (PushSubscription, error) {
	if old, err := scanPush(q.QueryRowContext(ctx, `SELECT `+pushCols+` FROM push_subscriptions WHERE endpoint = ?`, p.Endpoint)); err == nil {
		if err := CancelPushNotifications(ctx, q, old.ID, "replaced"); err != nil {
			return p, err
		}
		if _, err := q.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE id = ?`, old.ID); err != nil {
			return p, err
		}
	} else if !errors.Is(err, ErrNotFound) {
		return p, err
	}
	_, err := q.ExecContext(ctx, `INSERT INTO push_subscriptions (id, user_id, endpoint, p256dh, auth, label, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.UserID, p.Endpoint, p.P256dh, p.Auth, p.Label, ms(p.CreatedAt))
	return p, err
}

// UserPushSubscriptions lists a member's devices.
func UserPushSubscriptions(ctx context.Context, q Querier, userID string) ([]PushSubscription, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+pushCols+` FROM push_subscriptions WHERE user_id = ? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushSubscription
	for rows.Next() {
		p, err := scanPush(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPushSubscription loads a subscription by ID.
func GetPushSubscription(ctx context.Context, q Querier, id string) (PushSubscription, error) {
	return scanPush(q.QueryRowContext(ctx, `SELECT `+pushCols+` FROM push_subscriptions WHERE id = ?`, id))
}

// DeletePushSubscription removes a subscription and cancels its pending
// deliveries.
func DeletePushSubscription(ctx context.Context, q Querier, id, reason string) error {
	if err := CancelPushNotifications(ctx, q, id, reason); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE id = ?`, id)
	return err
}

// MarkPushResult records the last delivery result of a device.
func MarkPushResult(ctx context.Context, q Querier, id, lastError string, now time.Time) error {
	if lastError == "" {
		_, err := q.ExecContext(ctx, `UPDATE push_subscriptions SET last_success_at = ?, last_error = '' WHERE id = ?`, ms(now), id)
		return err
	}
	_, err := q.ExecContext(ctx, `UPDATE push_subscriptions SET last_error = ? WHERE id = ?`, lastError, id)
	return err
}

// ---- preferences and settings ---------------------------------------------

// NotificationPrefs are a member's own settings.
type NotificationPrefs struct {
	EmailEnabled bool
	QuietStart   string
	QuietEnd     string
}

// GetNotificationPrefs loads a member's settings (defaults: e-mail on,
// no quiet hours).
func GetNotificationPrefs(ctx context.Context, q Querier, userID string) (NotificationPrefs, error) {
	p := NotificationPrefs{EmailEnabled: true}
	var email int
	err := q.QueryRowContext(ctx, `SELECT email_enabled, quiet_start, quiet_end FROM notification_prefs WHERE user_id = ?`, userID).
		Scan(&email, &p.QuietStart, &p.QuietEnd)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	p.EmailEnabled = email == 1
	return p, err
}

// SaveNotificationPrefs writes a member's settings.
func SaveNotificationPrefs(ctx context.Context, q Querier, userID string, p NotificationPrefs, now time.Time) error {
	email := 0
	if p.EmailEnabled {
		email = 1
	}
	_, err := q.ExecContext(ctx, `INSERT INTO notification_prefs (user_id, email_enabled, quiet_start, quiet_end, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET email_enabled = excluded.email_enabled, quiet_start = excluded.quiet_start,
			quiet_end = excluded.quiet_end, updated_at = excluded.updated_at`, userID, email, p.QuietStart, p.QuietEnd, ms(now))
	return err
}

// GetNotificationSettings returns a household's settings JSON and version
// (nil and 0 if never saved).
func GetNotificationSettings(ctx context.Context, q Querier, hh string) (json.RawMessage, int64, error) {
	var s string
	var v int64
	err := q.QueryRowContext(ctx, `SELECT settings, version FROM notification_settings WHERE household_id = ?`, hh).Scan(&s, &v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	return json.RawMessage(s), v, err
}

// SaveNotificationSettings writes the settings if the version is still
// expected (0 before the first save).
func SaveNotificationSettings(ctx context.Context, q Querier, hh string, settings json.RawMessage, expected int64, by string, now time.Time) error {
	var res sql.Result
	var err error
	if expected == 0 {
		res, err = q.ExecContext(ctx, `INSERT INTO notification_settings (household_id, settings, version, updated_by, updated_at) VALUES (?, ?, 1, ?, ?)
			ON CONFLICT (household_id) DO NOTHING`, hh, string(settings), by, ms(now))
	} else {
		res, err = q.ExecContext(ctx, `UPDATE notification_settings SET settings = ?, version = version + 1, updated_by = ?, updated_at = ?
			WHERE household_id = ? AND version = ?`, string(settings), by, ms(now), hh, expected)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrConflict
	}
	return nil
}

// Recipient is a member as the notifier sees them.
type Recipient struct {
	UserID        string
	Role          string
	Locale        string
	Email         string
	EmailVerified bool
	Prefs         NotificationPrefs
}

// NotificationRecipients lists the members of a household with what the
// notifier needs.
func NotificationRecipients(ctx context.Context, q Querier, hh string) ([]Recipient, error) {
	rows, err := q.QueryContext(ctx, `SELECT u.id, m.role, u.locale, u.email, u.email_verified_at IS NOT NULL,
		COALESCE(p.email_enabled, 1), COALESCE(p.quiet_start, ''), COALESCE(p.quiet_end, '')
		FROM memberships m JOIN users u ON u.id = m.user_id LEFT JOIN notification_prefs p ON p.user_id = u.id
		WHERE m.household_id = ? AND u.disabled_at IS NULL ORDER BY m.created_at`, hh)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Recipient
	for rows.Next() {
		var r Recipient
		var verified, email int
		if err := rows.Scan(&r.UserID, &r.Role, &r.Locale, &r.Email, &verified, &email, &r.Prefs.QuietStart, &r.Prefs.QuietEnd); err != nil {
			return nil, err
		}
		r.EmailVerified, r.Prefs.EmailEnabled = verified == 1, email == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- e-mail verification ------------------------------------------------

// InsertEmailVerification stores a link's token hash.
func InsertEmailVerification(ctx context.Context, q Querier, hash, userID, email string, expires, now time.Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO email_verifications (token_hash, user_id, email, expires_at, created_at) VALUES (?, ?, ?, ?, ?)`,
		hash, userID, email, ms(expires), ms(now))
	return err
}

// ConfirmEmail uses a token: if it is valid and the account still has
// the address, the address counts as verified. The token is consumed.
func ConfirmEmail(ctx context.Context, q Querier, hash string, now time.Time) (string, error) {
	var userID, email string
	var expires int64
	err := q.QueryRowContext(ctx, `DELETE FROM email_verifications WHERE token_hash = ? RETURNING user_id, email, expires_at`, hash).
		Scan(&userID, &email, &expires)
	if err != nil {
		return "", notFound(err)
	}
	if !now.Before(fromMS(expires)) {
		return "", ErrNotFound
	}
	res, err := q.ExecContext(ctx, `UPDATE users SET email_verified_at = ? WHERE id = ? AND email = ?`, ms(now), userID, email)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound // the address changed since
	}
	_, err = q.ExecContext(ctx, `DELETE FROM email_verifications WHERE user_id = ?`, userID)
	return userID, err
}

// EmailVerifiedAt returns when a member's current address was confirmed.
func EmailVerifiedAt(ctx context.Context, q Querier, userID string) (*time.Time, error) {
	var v sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT email_verified_at FROM users WHERE id = ?`, userID).Scan(&v)
	return optTime(v), notFound(err)
}

// ---- instance secrets ---------------------------------------------------

// InstanceSecret returns a stored secret.
func InstanceSecret(ctx context.Context, q Querier, name string) (string, error) {
	var v string
	err := q.QueryRowContext(ctx, `SELECT value FROM instance_secrets WHERE name = ?`, name).Scan(&v)
	return v, notFound(err)
}

// PutInstanceSecret stores a secret unless it exists; it returns the
// stored value (the existing one if another process was first).
func PutInstanceSecret(ctx context.Context, q Querier, name, value string, now time.Time) (string, error) {
	if _, err := q.ExecContext(ctx, `INSERT INTO instance_secrets (name, value, created_at) VALUES (?, ?, ?) ON CONFLICT (name) DO NOTHING`,
		name, value, ms(now)); err != nil {
		return "", err
	}
	return InstanceSecret(ctx, q, name)
}
