// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
)

type storedPackage struct {
	Unit        string `json:"unit"`
	Amount      string `json:"amount"`
	ContentUnit string `json:"contentUnit"`
}

func ratText(v *big.Rat) sql.NullString {
	if v == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: v.RatString(), Valid: true}
}

func textRat(v sql.NullString) (*big.Rat, error) {
	if !v.Valid {
		return nil, nil
	}
	r, ok := new(big.Rat).SetString(v.String)
	if !ok {
		return nil, fmt.Errorf("stored factor %q", v.String)
	}
	return r, nil
}

func jsonText(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

// ingredientArgs returns the column values shared by insert and update.
func ingredientArgs(i catalog.Ingredient) ([]any, error) {
	pk := make([]storedPackage, 0, len(i.Packages))
	for _, p := range i.Packages {
		pk = append(pk, storedPackage{Unit: string(p.Unit), Amount: p.Amount.RatString(), ContentUnit: string(p.ContentUnit)})
	}
	syn, err := jsonText(nonNil(i.Synonyms))
	if err != nil {
		return nil, err
	}
	pks, err := jsonText(pk)
	if err != nil {
		return nil, err
	}
	al, err := jsonText(nonNil(i.Allergens))
	if err != nil {
		return nil, err
	}
	ex, err := jsonText(nonNil(i.ExcludesDiets))
	if err != nil {
		return nil, err
	}
	return []any{i.Name.De, i.Name.En, syn, string(i.Dimension), i.Category, ratText(i.GramsPerPiece), ratText(i.DensityGPerML),
		pks, al, ex, boolInt(i.Purchased)}, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

const ingredientCols = `id, COALESCE(household_id, ''), name_de, name_en, synonyms, dimension, category, grams_per_piece, density_g_per_ml,
	packages, allergens, excludes_diets, purchased, retired, version, created_at, updated_at`

func scanIngredient(row interface{ Scan(...any) error }) (catalog.Ingredient, error) {
	var i catalog.Ingredient
	var syn, pks, al, ex, dim string
	var gpp, dens sql.NullString
	var purchased, retired int
	var c, u int64
	if err := row.Scan(&i.ID, &i.HouseholdID, &i.Name.De, &i.Name.En, &syn, &dim, &i.Category, &gpp, &dens,
		&pks, &al, &ex, &purchased, &retired, &i.Version, &c, &u); err != nil {
		return i, notFound(err)
	}
	i.Dimension, i.Purchased, i.Retired, i.CreatedAt, i.UpdatedAt = quantity.Dimension(dim), purchased == 1, retired == 1, fromMS(c), fromMS(u)
	var stored []storedPackage
	for _, f := range []struct {
		raw string
		dst any
	}{{syn, &i.Synonyms}, {pks, &stored}, {al, &i.Allergens}, {ex, &i.ExcludesDiets}} {
		if err := json.Unmarshal([]byte(f.raw), f.dst); err != nil {
			return i, err
		}
	}
	var err error
	if i.GramsPerPiece, err = textRat(gpp); err != nil {
		return i, err
	}
	if i.DensityGPerML, err = textRat(dens); err != nil {
		return i, err
	}
	for _, p := range stored {
		a, ok := new(big.Rat).SetString(p.Amount)
		if !ok {
			return i, fmt.Errorf("stored package amount %q", p.Amount)
		}
		i.Packages = append(i.Packages, catalog.Package{Unit: quantity.Unit(p.Unit), Amount: a, ContentUnit: quantity.Unit(p.ContentUnit)})
	}
	return i, nil
}

// SyncBuiltinIngredients brings the built-in rows in line with the
// embedded catalog. Built-ins that disappeared are retired, not deleted,
// because recipes may still use them. It reports whether anything was
// written; an unchanged digest skips the work.
func SyncBuiltinIngredients(ctx context.Context, tx *sql.Tx, ings []catalog.Ingredient, digest string, now time.Time) (bool, error) {
	var cur string
	err := tx.QueryRowContext(ctx, `SELECT digest FROM catalog_state WHERE id = 1`).Scan(&cur)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if cur == digest {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS catalog_sync (id TEXT PRIMARY KEY)`); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM temp.catalog_sync`); err != nil {
		return false, err
	}
	for _, ing := range ings {
		args, err := ingredientArgs(ing)
		if err != nil {
			return false, err
		}
		// Only rows whose content changed get a new version.
		_, err = tx.ExecContext(ctx, `INSERT INTO ingredients (id, household_id, name_de, name_en, synonyms, dimension, category,
				grams_per_piece, density_g_per_ml, packages, allergens, excludes_diets, purchased, retired, version, created_at, updated_at)
			VALUES (?, NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 1, ?, ?)
			ON CONFLICT (id) DO UPDATE SET name_de = excluded.name_de, name_en = excluded.name_en, synonyms = excluded.synonyms,
				dimension = excluded.dimension, category = excluded.category, grams_per_piece = excluded.grams_per_piece,
				density_g_per_ml = excluded.density_g_per_ml, packages = excluded.packages, allergens = excluded.allergens,
				excludes_diets = excluded.excludes_diets, purchased = excluded.purchased, retired = 0,
				version = ingredients.version + 1, updated_at = excluded.updated_at
			WHERE ingredients.household_id IS NULL AND (ingredients.name_de, ingredients.name_en, ingredients.synonyms, ingredients.dimension,
				ingredients.category, ingredients.grams_per_piece, ingredients.density_g_per_ml, ingredients.packages, ingredients.allergens,
				ingredients.excludes_diets, ingredients.purchased, ingredients.retired)
				IS NOT (excluded.name_de, excluded.name_en, excluded.synonyms, excluded.dimension, excluded.category, excluded.grams_per_piece,
				excluded.density_g_per_ml, excluded.packages, excluded.allergens, excluded.excludes_diets, excluded.purchased, 0)`,
			append(append([]any{ing.ID}, args...), ms(now), ms(now))...)
		if err != nil {
			return false, fmt.Errorf("sync %s: %w", ing.ID, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO temp.catalog_sync (id) VALUES (?)`, ing.ID); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ingredients SET retired = 1, version = version + 1, updated_at = ?
		WHERE household_id IS NULL AND retired = 0 AND id NOT IN (SELECT id FROM temp.catalog_sync)`, ms(now)); err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO catalog_state (id, digest, synced_at) VALUES (1, ?, ?)
		ON CONFLICT (id) DO UPDATE SET digest = excluded.digest, synced_at = excluded.synced_at`, digest, ms(now))
	return err == nil, err
}

// ListIngredients returns the built-ins (including retired ones) and the
// custom ingredients of a household.
func ListIngredients(ctx context.Context, q Querier, householdID string) ([]catalog.Ingredient, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+ingredientCols+` FROM ingredients
		WHERE household_id IS NULL OR household_id = ? ORDER BY household_id IS NULL, id`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []catalog.Ingredient
	for rows.Next() {
		i, err := scanIngredient(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// CountCustomIngredients counts a household's own ingredients.
func CountCustomIngredients(ctx context.Context, q Querier, householdID string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM ingredients WHERE household_id = ?`, householdID).Scan(&n)
	return n, err
}

// GetIngredient loads a built-in or one of the household's ingredients.
// Other households' ingredients are not found.
func GetIngredient(ctx context.Context, q Querier, householdID, id string) (catalog.Ingredient, error) {
	return scanIngredient(q.QueryRowContext(ctx, `SELECT `+ingredientCols+` FROM ingredients
		WHERE id = ? AND (household_id IS NULL OR household_id = ?)`, id, householdID))
}

// InsertIngredient stores a custom ingredient (version 1).
func InsertIngredient(ctx context.Context, q Querier, i catalog.Ingredient, createdBy string) error {
	if i.HouseholdID == "" {
		return errors.New("custom ingredient without household")
	}
	args, err := ingredientArgs(i)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `INSERT INTO ingredients (id, household_id, name_de, name_en, synonyms, dimension, category,
			grams_per_piece, density_g_per_ml, packages, allergens, excludes_diets, purchased, retired, version, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 1, ?, ?, ?)`,
		append(append([]any{i.ID, i.HouseholdID}, args...), createdBy, ms(i.CreatedAt), ms(i.UpdatedAt))...)
	return err
}

// UpdateIngredient overwrites a custom ingredient if its version still
// equals expectedVersion (ErrConflict otherwise).
func UpdateIngredient(ctx context.Context, q Querier, i catalog.Ingredient, expectedVersion int64, now time.Time) error {
	args, err := ingredientArgs(i)
	if err != nil {
		return err
	}
	r, err := q.ExecContext(ctx, `UPDATE ingredients SET name_de = ?, name_en = ?, synonyms = ?, dimension = ?, category = ?,
			grams_per_piece = ?, density_g_per_ml = ?, packages = ?, allergens = ?, excludes_diets = ?, purchased = ?,
			version = version + 1, updated_at = ?
		WHERE id = ? AND household_id = ? AND version = ?`,
		append(args, ms(now), i.ID, i.HouseholdID, expectedVersion)...)
	if err := affected(r, err); err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrConflict
		}
		return err
	}
	return nil
}

// DeleteIngredient removes a custom ingredient of the household.
func DeleteIngredient(ctx context.Context, q Querier, householdID, id string) error {
	return affected(q.ExecContext(ctx, `DELETE FROM ingredients WHERE id = ? AND household_id = ?`, id, householdID))
}
