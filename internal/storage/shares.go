// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"time"
)

// RecipeShare is an invitation to copy one recipe version (ADR 0015).
type RecipeShare struct {
	ID            string
	TokenHash     string
	HouseholdID   string
	RecipeID      string
	RecipeVersion int
	IncludeSource bool
	CreatedBy     string
	CreatedByName string // filled by the read functions
	CreatedAt     time.Time
	ExpiresAt     time.Time
	RevokedAt     *time.Time
	AcceptedAt    *time.Time
	DeclinedAt    *time.Time
}

// Share states as the sharing household sees them.
const (
	ShareOpen     = "open"
	ShareAccepted = "accepted"
	ShareDeclined = "declined"
	ShareRevoked  = "revoked"
	ShareExpired  = "expired"
)

// Status is the state of the link at now.
func (s RecipeShare) Status(now time.Time) string {
	switch {
	case s.AcceptedAt != nil:
		return ShareAccepted
	case s.DeclinedAt != nil:
		return ShareDeclined
	case s.RevokedAt != nil:
		return ShareRevoked
	case !now.Before(s.ExpiresAt):
		return ShareExpired
	}
	return ShareOpen
}

// Usable reports whether the link can still be previewed, accepted or
// declined. Links are single use.
func (s RecipeShare) Usable(now time.Time) bool { return s.Status(now) == ShareOpen }

const shareCols = `s.id, s.token_hash, s.household_id, s.recipe_id, s.recipe_version, s.include_source, s.created_by,
	COALESCE(u.display_name, ''), s.created_at, s.expires_at, s.revoked_at, s.accepted_at, s.declined_at`

func scanShare(row interface{ Scan(...any) error }) (RecipeShare, error) {
	var s RecipeShare
	var include int
	var c, e int64
	var revoked, accepted, declined sql.NullInt64
	if err := row.Scan(&s.ID, &s.TokenHash, &s.HouseholdID, &s.RecipeID, &s.RecipeVersion, &include, &s.CreatedBy,
		&s.CreatedByName, &c, &e, &revoked, &accepted, &declined); err != nil {
		return s, notFound(err)
	}
	s.IncludeSource, s.CreatedAt, s.ExpiresAt = include == 1, fromMS(c), fromMS(e)
	s.RevokedAt, s.AcceptedAt, s.DeclinedAt = optTime(revoked), optTime(accepted), optTime(declined)
	return s, nil
}

// InsertRecipeShare stores a new invitation.
func InsertRecipeShare(ctx context.Context, q Querier, s RecipeShare) error {
	_, err := q.ExecContext(ctx, `INSERT INTO recipe_shares (id, token_hash, household_id, recipe_id, recipe_version, include_source,
		created_by, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.TokenHash, s.HouseholdID, s.RecipeID, s.RecipeVersion, boolInt(s.IncludeSource), s.CreatedBy, ms(s.CreatedAt), ms(s.ExpiresAt))
	return err
}

// GetRecipeShareByTokenHash loads an invitation by its token hash.
func GetRecipeShareByTokenHash(ctx context.Context, q Querier, tokenHash string) (RecipeShare, error) {
	return scanShare(q.QueryRowContext(ctx, `SELECT `+shareCols+` FROM recipe_shares s LEFT JOIN users u ON u.id = s.created_by
		WHERE s.token_hash = ?`, tokenHash))
}

// GetRecipeShare loads one invitation of a household's recipe.
func GetRecipeShare(ctx context.Context, q Querier, householdID, recipeID, id string) (RecipeShare, error) {
	return scanShare(q.QueryRowContext(ctx, `SELECT `+shareCols+` FROM recipe_shares s LEFT JOIN users u ON u.id = s.created_by
		WHERE s.household_id = ? AND s.recipe_id = ? AND s.id = ?`, householdID, recipeID, id))
}

// ListRecipeShares returns the invitations of a recipe, newest first.
// Expired and revoked ones are included for 30 days so their count stays
// visible for a while.
func ListRecipeShares(ctx context.Context, q Querier, householdID, recipeID string, now time.Time) ([]RecipeShare, error) {
	since := ms(now.Add(-30 * 24 * time.Hour))
	rows, err := q.QueryContext(ctx, `SELECT `+shareCols+` FROM recipe_shares s LEFT JOIN users u ON u.id = s.created_by
		WHERE s.household_id = ? AND s.recipe_id = ? AND s.expires_at > ? AND (s.revoked_at IS NULL OR s.revoked_at > ?)
		ORDER BY s.created_at DESC, s.id DESC`, householdID, recipeID, since, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RecipeShare{}
	for rows.Next() {
		s, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// CountOpenRecipeShares counts usable invitations of a household.
func CountOpenRecipeShares(ctx context.Context, q Querier, householdID string, now time.Time) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM recipe_shares WHERE household_id = ? AND revoked_at IS NULL
		AND accepted_at IS NULL AND declined_at IS NULL AND expires_at > ?`,
		householdID, ms(now)).Scan(&n)
	return n, err
}

// RevokeRecipeShare ends an open invitation; used or revoked ones are ErrNotFound.
func RevokeRecipeShare(ctx context.Context, q Querier, householdID, recipeID, id string, now time.Time) error {
	r, err := q.ExecContext(ctx, `UPDATE recipe_shares SET revoked_at = ? WHERE household_id = ? AND recipe_id = ? AND id = ?
		AND revoked_at IS NULL AND accepted_at IS NULL AND declined_at IS NULL`, ms(now), householdID, recipeID, id)
	return affected(r, err)
}

// CloseRecipeShare marks an open link as accepted or declined. It
// succeeds only once, so concurrent requests cannot both use the link.
func CloseRecipeShare(ctx context.Context, q Querier, id string, accepted bool, now time.Time) error {
	col := "declined_at"
	if accepted {
		col = "accepted_at"
	}
	r, err := q.ExecContext(ctx, `UPDATE recipe_shares SET `+col+` = ? WHERE id = ? AND revoked_at IS NULL
		AND accepted_at IS NULL AND declined_at IS NULL AND expires_at > ?`, ms(now), id, ms(now))
	return affected(r, err)
}

// FindCopy returns the ID of a recipe in the household that is a copy of
// the given original version (not deleted), or ErrNotFound.
func FindCopy(ctx context.Context, q Querier, householdID, originalID string, version int) (string, error) {
	var id string
	err := q.QueryRowContext(ctx, `SELECT id FROM recipes WHERE household_id = ? AND copied_from_recipe = ? AND copied_from_version = ?
		AND deleted_at IS NULL ORDER BY created_at LIMIT 1`, householdID, originalID, version).Scan(&id)
	return id, notFound(err)
}

// GetRecipeAnyState loads the household and deletion state of a recipe
// by ID alone, for share tokens that name it.
func GetRecipeAnyState(ctx context.Context, q Querier, id string) (householdID string, deleted bool, err error) {
	var del sql.NullInt64
	err = q.QueryRowContext(ctx, `SELECT household_id, deleted_at FROM recipes WHERE id = ?`, id).Scan(&householdID, &del)
	return householdID, del.Valid, notFound(err)
}
