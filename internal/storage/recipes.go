// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Recipe is the metadata of a recipe plus denormalized fields of its
// current version.
type Recipe struct {
	ID             string
	HouseholdID    string
	CurrentVersion int
	Title          string
	Origin         string
	SourceURL      string
	TotalMinutes   int
	ActiveMinutes  int
	Servings       int
	BatchSuitable  bool
	Unmapped       int
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	// Shared copies (ADR 0015): the original, which the copy's household
	// cannot resolve, and the sharing household's name when saved.
	CopiedFromRecipe  string
	CopiedFromVersion int
	SharedBy          string
	// Per viewer and per household extras, filled by the read functions.
	Tags       []string
	Favorite   bool
	EveryWeeks *int
	// InVotes is false for a recipe kept out of the weekly votes on purpose.
	InVotes bool
}

// RecipeVersion is one immutable version.
type RecipeVersion struct {
	RecipeID         string
	Number           int
	Content          json.RawMessage
	Note             string
	CreatedBy        string
	CreatedByService string
	CreatedAt        time.Time
}

// RecipeIndex is what filters and search see of the current version.
type RecipeIndex struct {
	Tags          []string
	Devices       []string
	IngredientIDs []string
	SearchBody    string
}

// SortKey folds a title for ordering: lower case, without diacritics, so
// "Ölkuchen" sorts next to "Olivenbrot".
func SortKey(title string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	s, _, err := transform.String(t, strings.ToLower(title))
	if err != nil {
		return strings.ToLower(title)
	}
	return strings.ReplaceAll(s, "ß", "ss")
}

// InsertRecipe stores a new recipe row; its first version is inserted
// separately in the same transaction.
func InsertRecipe(ctx context.Context, q Querier, r Recipe) error {
	_, err := q.ExecContext(ctx, `INSERT INTO recipes (id, household_id, current_version, title, sort_key, origin, source_url,
			total_minutes, active_minutes, servings, batch_suitable, unmapped, created_by, created_at, updated_at,
			copied_from_recipe, copied_from_version, shared_by)
		VALUES (?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?, NULLIF(?, ''), NULLIF(?, 0), NULLIF(?, ''))`,
		r.ID, r.HouseholdID, r.CurrentVersion, r.Title, SortKey(r.Title), r.Origin, r.SourceURL,
		r.TotalMinutes, r.ActiveMinutes, r.Servings, boolInt(r.BatchSuitable), r.Unmapped, r.CreatedBy, ms(r.CreatedAt), ms(r.UpdatedAt),
		r.CopiedFromRecipe, r.CopiedFromVersion, r.SharedBy)
	return err
}

// InsertRecipeVersion appends a version. Versions are immutable (a
// trigger rejects updates).
func InsertRecipeVersion(ctx context.Context, q Querier, v RecipeVersion) error {
	_, err := q.ExecContext(ctx, `INSERT INTO recipe_versions (recipe_id, number, content, note, created_by, created_by_service, created_at)
		VALUES (?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), ?)`,
		v.RecipeID, v.Number, string(v.Content), v.Note, v.CreatedBy, v.CreatedByService, ms(v.CreatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// AdvanceRecipe points the recipe at a new current version if the stored
// current version still equals expected (ErrConflict otherwise).
func AdvanceRecipe(ctx context.Context, q Querier, r Recipe, expected int) error {
	res, err := q.ExecContext(ctx, `UPDATE recipes SET current_version = ?, title = ?, sort_key = ?, total_minutes = ?, active_minutes = ?,
			servings = ?, batch_suitable = ?, unmapped = ?, updated_at = ?
		WHERE id = ? AND household_id = ? AND current_version = ? AND deleted_at IS NULL`,
		r.CurrentVersion, r.Title, SortKey(r.Title), r.TotalMinutes, r.ActiveMinutes, r.Servings, boolInt(r.BatchSuitable), r.Unmapped,
		ms(r.UpdatedAt), r.ID, r.HouseholdID, expected)
	if err := affected(res, err); err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrConflict
		}
		return err
	}
	return nil
}

// IndexRecipe replaces the filter and search rows of a recipe.
func IndexRecipe(ctx context.Context, q Querier, recipeID, title string, idx RecipeIndex) error {
	for _, stmt := range []string{
		`DELETE FROM recipe_tags WHERE recipe_id = ?`, `DELETE FROM recipe_devices WHERE recipe_id = ?`,
		`DELETE FROM recipe_ingredients WHERE recipe_id = ?`, `DELETE FROM recipe_search WHERE recipe_id = ?`,
	} {
		if _, err := q.ExecContext(ctx, stmt, recipeID); err != nil {
			return err
		}
	}
	for _, set := range []struct {
		stmt   string
		values []string
	}{
		{`INSERT INTO recipe_tags (recipe_id, tag) VALUES (?, ?)`, idx.Tags},
		{`INSERT INTO recipe_devices (recipe_id, device) VALUES (?, ?)`, idx.Devices},
		{`INSERT INTO recipe_ingredients (recipe_id, ingredient_id) VALUES (?, ?)`, idx.IngredientIDs},
	} {
		for _, v := range set.values {
			if _, err := q.ExecContext(ctx, set.stmt, recipeID, v); err != nil {
				return err
			}
		}
	}
	_, err := q.ExecContext(ctx, `INSERT INTO recipe_search (recipe_id, title, body) VALUES (?, ?, ?)`, recipeID, title, idx.SearchBody)
	return err
}

const recipeCols = `r.id, r.household_id, r.current_version, r.title, r.origin, COALESCE(r.source_url, ''), r.total_minutes, r.active_minutes,
	r.servings, r.batch_suitable, r.unmapped, COALESCE(r.created_by, ''), r.created_at, r.updated_at,
	(SELECT json_group_array(tag) FROM (SELECT tag FROM recipe_tags t WHERE t.recipe_id = r.id ORDER BY tag)),
	EXISTS (SELECT 1 FROM recipe_favorites f WHERE f.recipe_id = r.id AND f.user_id = ?),
	(SELECT every_weeks FROM recipe_recurrences rr WHERE rr.recipe_id = r.id), COALESCE(r.shared_by, ''), r.in_votes`

func scanRecipe(row interface{ Scan(...any) error }) (Recipe, error) {
	var r Recipe
	var batch, fav, inVotes int
	var c, u int64
	var tags string
	var every sql.NullInt64
	if err := row.Scan(&r.ID, &r.HouseholdID, &r.CurrentVersion, &r.Title, &r.Origin, &r.SourceURL, &r.TotalMinutes, &r.ActiveMinutes,
		&r.Servings, &batch, &r.Unmapped, &r.CreatedBy, &c, &u, &tags, &fav, &every, &r.SharedBy, &inVotes); err != nil {
		return r, notFound(err)
	}
	r.BatchSuitable, r.Favorite, r.CreatedAt, r.UpdatedAt, r.InVotes = batch == 1, fav == 1, fromMS(c), fromMS(u), inVotes == 1
	if every.Valid {
		v := int(every.Int64)
		r.EveryWeeks = &v
	}
	if err := json.Unmarshal([]byte(tags), &r.Tags); err != nil {
		return r, err
	}
	return r, nil
}

// GetRecipe loads a recipe of the household that is not deleted. viewer
// is the user whose favorite flag is reported (empty for tokens).
func GetRecipe(ctx context.Context, q Querier, householdID, id, viewer string) (Recipe, error) {
	return scanRecipe(q.QueryRowContext(ctx, `SELECT `+recipeCols+` FROM recipes r
		WHERE r.id = ? AND r.household_id = ? AND r.deleted_at IS NULL`, viewer, id, householdID))
}

// GetRecipeVersion loads one version of a recipe.
func GetRecipeVersion(ctx context.Context, q Querier, recipeID string, number int) (RecipeVersion, error) {
	var v RecipeVersion
	var content string
	var c int64
	var by, bySvc sql.NullString
	err := q.QueryRowContext(ctx, `SELECT recipe_id, number, content, note, created_by, created_by_service, created_at
		FROM recipe_versions WHERE recipe_id = ? AND number = ?`, recipeID, number).Scan(&v.RecipeID, &v.Number, &content, &v.Note, &by, &bySvc, &c)
	if err != nil {
		return v, notFound(err)
	}
	v.Content, v.CreatedBy, v.CreatedByService, v.CreatedAt = json.RawMessage(content), by.String, bySvc.String, fromMS(c)
	return v, nil
}

// ListRecipeVersions returns the versions of a recipe, newest first,
// without their content.
func ListRecipeVersions(ctx context.Context, q Querier, recipeID string) ([]RecipeVersion, error) {
	rows, err := q.QueryContext(ctx, `SELECT number, note, COALESCE(created_by, ''), COALESCE(created_by_service, ''), created_at
		FROM recipe_versions WHERE recipe_id = ? ORDER BY number DESC`, recipeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecipeVersion
	for rows.Next() {
		v := RecipeVersion{RecipeID: recipeID}
		var c int64
		if err := rows.Scan(&v.Number, &v.Note, &v.CreatedBy, &v.CreatedByService, &c); err != nil {
			return nil, err
		}
		v.CreatedAt = fromMS(c)
		out = append(out, v)
	}
	return out, rows.Err()
}

// RecipeFilter selects recipes of a household. Results are ordered by
// folded title and ID; After is the key of the last item of the previous
// page (see RecipeCursor).
type RecipeFilter struct {
	HouseholdID     string
	Viewer          string
	Query           string // full text; words are prefix-matched and ANDed
	Tags            []string
	Device          string
	FavoritesOnly   bool
	BatchOnly       bool
	MaxTotalMinutes int
	ExcludeIDs      []string // e.g. recipes the household's rules exclude from votes
	InVotes         *bool    // only recipes in (true) or kept out of (false) the votes
	Limit           int
	After           string
}

// RecipeCursor is the keyset position after r.
func RecipeCursor(r Recipe) string { return SortKey(r.Title) + "\x00" + r.ID }

// FTSQuery turns user input into a safe FTS5 query: every word becomes a
// quoted prefix term. It returns "" when nothing searchable is left.
func FTSQuery(input string) string {
	var terms []string
	for _, w := range strings.FieldsFunc(input, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len(terms) == 8 {
			break
		}
		terms = append(terms, `"`+w+`"*`)
	}
	return strings.Join(terms, " ")
}

// ListRecipes returns one page of recipes.
func ListRecipes(ctx context.Context, q Querier, f RecipeFilter) ([]Recipe, error) {
	where := []string{"r.household_id = ?", "r.deleted_at IS NULL"}
	args := []any{f.Viewer, f.HouseholdID}
	if f.Query != "" {
		where = append(where, "r.id IN (SELECT recipe_id FROM recipe_search WHERE recipe_search MATCH ?)")
		args = append(args, f.Query)
	}
	for _, t := range f.Tags {
		where = append(where, "EXISTS (SELECT 1 FROM recipe_tags t WHERE t.recipe_id = r.id AND t.tag = ?)")
		args = append(args, t)
	}
	if f.Device != "" {
		where = append(where, "EXISTS (SELECT 1 FROM recipe_devices d WHERE d.recipe_id = r.id AND d.device = ?)")
		args = append(args, f.Device)
	}
	if f.FavoritesOnly {
		where = append(where, "EXISTS (SELECT 1 FROM recipe_favorites f WHERE f.recipe_id = r.id AND f.user_id = ?)")
		args = append(args, f.Viewer)
	}
	if f.BatchOnly {
		where = append(where, "r.batch_suitable = 1")
	}
	if f.MaxTotalMinutes > 0 {
		where = append(where, "r.total_minutes <= ?")
		args = append(args, f.MaxTotalMinutes)
	}
	if f.InVotes != nil {
		where = append(where, "r.in_votes = ?")
		args = append(args, boolInt(*f.InVotes))
	}
	if len(f.ExcludeIDs) > 0 {
		where = append(where, "r.id NOT IN (SELECT value FROM json_each(?))")
		ids, err := json.Marshal(f.ExcludeIDs)
		if err != nil {
			return nil, err
		}
		args = append(args, string(ids))
	}
	if f.After != "" {
		key, id, _ := strings.Cut(f.After, "\x00")
		where = append(where, "(r.sort_key, r.id) > (?, ?)")
		args = append(args, key, id)
	}
	args = append(args, f.Limit)
	rows, err := q.QueryContext(ctx, `SELECT `+recipeCols+` FROM recipes r WHERE `+strings.Join(where, " AND ")+`
		ORDER BY r.sort_key, r.id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Recipe
	for rows.Next() {
		r, err := scanRecipe(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RecipeTags lists the tags in use in a household with their counts.
func RecipeTags(ctx context.Context, q Querier, householdID string) (map[string]int, error) {
	rows, err := q.QueryContext(ctx, `SELECT t.tag, count(*) FROM recipe_tags t JOIN recipes r ON r.id = t.recipe_id
		WHERE r.household_id = ? AND r.deleted_at IS NULL GROUP BY t.tag`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var tag string
		var n int
		if err := rows.Scan(&tag, &n); err != nil {
			return nil, err
		}
		out[tag] = n
	}
	return out, rows.Err()
}

// DeleteRecipe marks a recipe deleted. Its versions stay for history
// (plans of past weeks refer to them); it disappears from lists and
// search.
func DeleteRecipe(ctx context.Context, q Querier, householdID, id string, now time.Time) error {
	if err := affected(q.ExecContext(ctx, `UPDATE recipes SET deleted_at = ?, updated_at = ? WHERE id = ? AND household_id = ? AND deleted_at IS NULL`,
		ms(now), ms(now), id, householdID)); err != nil {
		return err
	}
	for _, stmt := range []string{`DELETE FROM recipe_search WHERE recipe_id = ?`, `DELETE FROM recipe_favorites WHERE recipe_id = ?`,
		`DELETE FROM recipe_recurrences WHERE recipe_id = ?`, `DELETE FROM recipe_ingredients WHERE recipe_id = ?`} {
		if _, err := q.ExecContext(ctx, stmt, id); err != nil {
			return err
		}
	}
	return nil
}

// SetFavorite marks or unmarks a recipe as a favorite of a user.
func SetFavorite(ctx context.Context, q Querier, recipeID, userID string, on bool, now time.Time) error {
	if on {
		_, err := q.ExecContext(ctx, `INSERT INTO recipe_favorites (recipe_id, user_id, created_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
			recipeID, userID, ms(now))
		return err
	}
	_, err := q.ExecContext(ctx, `DELETE FROM recipe_favorites WHERE recipe_id = ? AND user_id = ?`, recipeID, userID)
	return err
}

// SetRecurrence sets or (everyWeeks 0) removes the recurrence rule.
func SetRecurrence(ctx context.Context, q Querier, recipeID string, everyWeeks int, by string, now time.Time) error {
	if everyWeeks == 0 {
		_, err := q.ExecContext(ctx, `DELETE FROM recipe_recurrences WHERE recipe_id = ?`, recipeID)
		return err
	}
	_, err := q.ExecContext(ctx, `INSERT INTO recipe_recurrences (recipe_id, every_weeks, created_by, created_at, updated_at)
		VALUES (?, ?, NULLIF(?, ''), ?, ?)
		ON CONFLICT (recipe_id) DO UPDATE SET every_weeks = excluded.every_weeks, updated_at = excluded.updated_at`,
		recipeID, everyWeeks, by, ms(now), ms(now))
	return err
}

// IngredientInUse reports whether a current recipe version of the
// household uses the ingredient.
func IngredientInUse(ctx context.Context, q Querier, householdID, ingredientID string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM recipe_ingredients i JOIN recipes r ON r.id = i.recipe_id
		WHERE r.household_id = ? AND r.deleted_at IS NULL AND i.ingredient_id = ?`, householdID, ingredientID).Scan(&n)
	return n > 0, err
}

// SetInVotes keeps a recipe out of the weekly votes (false) or lets it
// in again (true).
func SetInVotes(ctx context.Context, q Querier, recipeID string, on bool) error {
	_, err := q.ExecContext(ctx, `UPDATE recipes SET in_votes = ? WHERE id = ?`, boolInt(on), recipeID)
	return err
}
