// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"time"
)

// CalendarFeed is a user's secret iCal feed for a household.
type CalendarFeed struct {
	ID          string
	HouseholdID string
	UserID      string
	TokenHint   string
	CreatedAt   time.Time
	LastUsedAt  *time.Time
}

// ReplaceCalendarFeed creates the feed or replaces its token.
func ReplaceCalendarFeed(ctx context.Context, q Querier, f CalendarFeed, tokenHash string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO calendar_feeds (id, household_id, user_id, token_hash, token_hint, created_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (household_id, user_id) DO UPDATE SET token_hash = excluded.token_hash, token_hint = excluded.token_hint,
			created_at = excluded.created_at, last_used_at = NULL`,
		f.ID, f.HouseholdID, f.UserID, tokenHash, f.TokenHint, ms(f.CreatedAt))
	return err
}

// GetCalendarFeed returns a user's feed for a household.
func GetCalendarFeed(ctx context.Context, q Querier, householdID, userID string) (CalendarFeed, error) {
	return scanFeed(q.QueryRowContext(ctx, `SELECT id, household_id, user_id, token_hint, created_at, last_used_at
		FROM calendar_feeds WHERE household_id = ? AND user_id = ?`, householdID, userID))
}

// CalendarFeedByToken resolves a feed whose user is still a member.
func CalendarFeedByToken(ctx context.Context, q Querier, tokenHash string) (CalendarFeed, error) {
	return scanFeed(q.QueryRowContext(ctx, `SELECT f.id, f.household_id, f.user_id, f.token_hint, f.created_at, f.last_used_at
		FROM calendar_feeds f JOIN memberships m ON m.household_id = f.household_id AND m.user_id = f.user_id
		JOIN users u ON u.id = f.user_id
		WHERE f.token_hash = ? AND u.disabled_at IS NULL`, tokenHash))
}

func scanFeed(row interface{ Scan(...any) error }) (CalendarFeed, error) {
	var f CalendarFeed
	var c int64
	var used sql.NullInt64
	if err := row.Scan(&f.ID, &f.HouseholdID, &f.UserID, &f.TokenHint, &c, &used); err != nil {
		return f, notFound(err)
	}
	f.CreatedAt, f.LastUsedAt = fromMS(c), optTime(used)
	return f, nil
}

// TouchCalendarFeed records a fetch.
func TouchCalendarFeed(ctx context.Context, q Querier, id string, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE calendar_feeds SET last_used_at = ? WHERE id = ?`, ms(now), id)
	return err
}

// DeleteCalendarFeed revokes a feed.
func DeleteCalendarFeed(ctx context.Context, q Querier, householdID, userID string) error {
	return affected(q.ExecContext(ctx, `DELETE FROM calendar_feeds WHERE household_id = ? AND user_id = ?`, householdID, userID))
}
