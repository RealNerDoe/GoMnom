// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Rating is one member's verdict on one cooking.
type Rating struct {
	HouseholdID   string
	Week          string
	Slot          int
	UserID        string
	RecipeID      string
	RecipeVersion int
	Taste         int    // 0 when not given
	Effort        string // easy, normal, too_much or empty
	Repeat        string // yes, maybe, no or empty
	Comment       string
	Skipped       bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

const ratingCols = `household_id, week, slot_index, user_id, recipe_id, recipe_version, COALESCE(taste, 0), COALESCE(effort, ''),
	COALESCE(repeat_wish, ''), comment, skipped, created_at, updated_at`

func scanRating(row interface{ Scan(...any) error }) (Rating, error) {
	var r Rating
	var skipped int
	var c, u int64
	if err := row.Scan(&r.HouseholdID, &r.Week, &r.Slot, &r.UserID, &r.RecipeID, &r.RecipeVersion, &r.Taste, &r.Effort, &r.Repeat,
		&r.Comment, &skipped, &c, &u); err != nil {
		return r, notFound(err)
	}
	r.Skipped, r.CreatedAt, r.UpdatedAt = skipped == 1, fromMS(c), fromMS(u)
	return r, nil
}

func scanRatings(rows *sql.Rows, err error) ([]Rating, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rating
	for rows.Next() {
		r, err := scanRating(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func nullInt(v int) any {
	if v == 0 {
		return nil
	}
	return v
}

func nullText(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// SaveRating stores or replaces a member's rating of a cooking.
func SaveRating(ctx context.Context, q Querier, r Rating, now time.Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO ratings (household_id, week, slot_index, user_id, recipe_id, recipe_version, taste, effort,
		repeat_wish, comment, skipped, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (household_id, week, slot_index, user_id) DO UPDATE SET taste = excluded.taste, effort = excluded.effort,
			repeat_wish = excluded.repeat_wish, comment = excluded.comment, skipped = excluded.skipped, updated_at = excluded.updated_at`,
		r.HouseholdID, r.Week, r.Slot, r.UserID, r.RecipeID, r.RecipeVersion, nullInt(r.Taste), nullText(r.Effort), nullText(r.Repeat),
		r.Comment, boolInt(r.Skipped), ms(now), ms(now))
	return err
}

// GetRating loads a member's rating of a cooking.
func GetRating(ctx context.Context, q Querier, hh, week string, slot int, userID string) (Rating, error) {
	return scanRating(q.QueryRowContext(ctx, `SELECT `+ratingCols+` FROM ratings WHERE household_id = ? AND week = ? AND slot_index = ? AND user_id = ?`,
		hh, week, slot, userID))
}

// UserRatings returns a member's ratings in a household, newest first.
func UserRatings(ctx context.Context, q Querier, hh, userID string, limit int) ([]Rating, error) {
	return scanRatings(q.QueryContext(ctx, `SELECT `+ratingCols+` FROM ratings WHERE household_id = ? AND user_id = ?
		ORDER BY week DESC, slot_index DESC LIMIT ?`, hh, userID, limit))
}

// HouseholdRatings returns all ratings that were not skipped.
func HouseholdRatings(ctx context.Context, q Querier, hh string) ([]Rating, error) {
	return scanRatings(q.QueryContext(ctx, `SELECT `+ratingCols+` FROM ratings WHERE household_id = ? AND skipped = 0 ORDER BY week, slot_index`, hh))
}

// RecipeRatings returns the ratings of one recipe (all versions).
func RecipeRatings(ctx context.Context, q Querier, hh, recipeID string) ([]Rating, error) {
	return scanRatings(q.QueryContext(ctx, `SELECT `+ratingCols+` FROM ratings WHERE household_id = ? AND recipe_id = ? AND skipped = 0`, hh, recipeID))
}

// Preference is an explicit like or dislike of a member.
type Preference struct {
	Kind  string // tag or ingredient
	Key   string
	Value string // like or dislike
}

// MemberPreferences returns explicit preferences; userID empty for all
// members of the household.
func MemberPreferences(ctx context.Context, q Querier, hh, userID string) (map[string][]Preference, error) {
	rows, err := q.QueryContext(ctx, `SELECT user_id, kind, key, value FROM member_preferences WHERE household_id = ? AND (? = '' OR user_id = ?)
		ORDER BY user_id, kind, key`, hh, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Preference{}
	for rows.Next() {
		var u string
		var p Preference
		if err := rows.Scan(&u, &p.Kind, &p.Key, &p.Value); err != nil {
			return nil, err
		}
		out[u] = append(out[u], p)
	}
	return out, rows.Err()
}

// ReplacePreferences sets a member's explicit preferences.
func ReplacePreferences(ctx context.Context, q Querier, hh, userID string, prefs []Preference, now time.Time) error {
	if _, err := q.ExecContext(ctx, `DELETE FROM member_preferences WHERE household_id = ? AND user_id = ?`, hh, userID); err != nil {
		return err
	}
	for _, p := range prefs {
		if _, err := q.ExecContext(ctx, `INSERT INTO member_preferences (household_id, user_id, kind, key, value, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
			hh, userID, p.Kind, p.Key, p.Value, ms(now)); err != nil {
			return err
		}
	}
	return nil
}

// GetRecommendationSettings returns the stored JSON and version (nil and
// 0 if never saved).
func GetRecommendationSettings(ctx context.Context, q Querier, hh string) (json.RawMessage, int64, error) {
	var s string
	var v int64
	err := q.QueryRowContext(ctx, `SELECT settings, version FROM recommendation_settings WHERE household_id = ?`, hh).Scan(&s, &v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	return json.RawMessage(s), v, err
}

// SaveRecommendationSettings writes the settings if the version is still
// expected (0 before the first save).
func SaveRecommendationSettings(ctx context.Context, q Querier, hh string, settings json.RawMessage, expected int64, by string, now time.Time) error {
	var res sql.Result
	var err error
	if expected == 0 {
		res, err = q.ExecContext(ctx, `INSERT INTO recommendation_settings (household_id, settings, version, updated_by, updated_at) VALUES (?, ?, 1, ?, ?)
			ON CONFLICT (household_id) DO NOTHING`, hh, string(settings), by, ms(now))
	} else {
		res, err = q.ExecContext(ctx, `UPDATE recommendation_settings SET settings = ?, version = version + 1, updated_by = ?, updated_at = ?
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

// GetNutritionTarget returns the stored JSON and version (nil and 0 if
// never saved).
func GetNutritionTarget(ctx context.Context, q Querier, hh string) (json.RawMessage, int64, error) {
	var s string
	var v int64
	err := q.QueryRowContext(ctx, `SELECT target, version FROM nutrition_targets WHERE household_id = ?`, hh).Scan(&s, &v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	return json.RawMessage(s), v, err
}

// SaveNutritionTarget writes the target if the version is still expected
// (0 before the first save).
func SaveNutritionTarget(ctx context.Context, q Querier, hh string, target json.RawMessage, expected int64, by string, now time.Time) error {
	var res sql.Result
	var err error
	if expected == 0 {
		res, err = q.ExecContext(ctx, `INSERT INTO nutrition_targets (household_id, target, version, updated_by, updated_at) VALUES (?, ?, 1, ?, ?)
			ON CONFLICT (household_id) DO NOTHING`, hh, string(target), by, ms(now))
	} else {
		res, err = q.ExecContext(ctx, `UPDATE nutrition_targets SET target = ?, version = version + 1, updated_by = ?, updated_at = ?
			WHERE household_id = ? AND version = ?`, string(target), by, ms(now), hh, expected)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrConflict
	}
	return nil
}

// CookedSlot is a cooking marked as cooked.
type CookedSlot struct {
	Week     string
	Slot     int
	CookedAt time.Time
}

// CookedSince lists cookings marked as cooked from since on, newest first.
func CookedSince(ctx context.Context, q Querier, hh string, since time.Time) ([]CookedSlot, error) {
	rows, err := q.QueryContext(ctx, `SELECT week, slot_index, cooked_at FROM cooked WHERE household_id = ? AND cooked_at >= ?
		ORDER BY cooked_at DESC`, hh, ms(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CookedSlot
	for rows.Next() {
		var c CookedSlot
		var at int64
		if err := rows.Scan(&c.Week, &c.Slot, &at); err != nil {
			return nil, err
		}
		c.CookedAt = fromMS(at)
		out = append(out, c)
	}
	return out, rows.Err()
}
