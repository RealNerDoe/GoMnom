// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"math/big"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/estimate"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
)

// PriceEntry is one observed price of an ingredient.
type PriceEntry struct {
	ID           string
	HouseholdID  string
	IngredientID string
	estimate.Price
	CreatedBy string
	CreatedAt time.Time
}

// InsertPrice appends a price observation.
func InsertPrice(ctx context.Context, q Querier, p PriceEntry) error {
	_, err := q.ExecContext(ctx, `INSERT INTO ingredient_prices (id, household_id, ingredient_id, price_cents, amount, unit, store, observed_on, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?)`,
		p.ID, p.HouseholdID, p.IngredientID, p.Cents, p.Amount.RatString(), string(p.Unit), p.Store, p.ObservedOn, p.CreatedBy, ms(p.CreatedAt))
	return err
}

func scanPrice(row interface{ Scan(...any) error }) (PriceEntry, error) {
	var p PriceEntry
	var amount, unit string
	var c int64
	if err := row.Scan(&p.ID, &p.HouseholdID, &p.IngredientID, &p.Cents, &amount, &unit, &p.Store, &p.ObservedOn, &p.CreatedBy, &c); err != nil {
		return p, notFound(err)
	}
	a, ok := new(big.Rat).SetString(amount)
	if !ok {
		return p, sql.ErrNoRows
	}
	p.Amount, p.Unit, p.CreatedAt = a, quantity.Unit(unit), fromMS(c)
	return p, nil
}

const priceCols = `id, household_id, ingredient_id, price_cents, amount, unit, store, observed_on, COALESCE(created_by, ''), created_at`

// CurrentPrices returns the newest price per ingredient of a household.
func CurrentPrices(ctx context.Context, q Querier, householdID string) (map[string]PriceEntry, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+priceCols+` FROM (
			SELECT *, row_number() OVER (PARTITION BY ingredient_id ORDER BY observed_on DESC, created_at DESC) AS n
			FROM ingredient_prices WHERE household_id = ?) WHERE n = 1`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]PriceEntry{}
	for rows.Next() {
		p, err := scanPrice(rows)
		if err != nil {
			return nil, err
		}
		out[p.IngredientID] = p
	}
	return out, rows.Err()
}

// PriceHistory lists the prices of one ingredient, newest first.
func PriceHistory(ctx context.Context, q Querier, householdID, ingredientID string) ([]PriceEntry, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+priceCols+` FROM ingredient_prices WHERE household_id = ? AND ingredient_id = ?
		ORDER BY observed_on DESC, created_at DESC LIMIT 100`, householdID, ingredientID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PriceEntry
	for rows.Next() {
		p, err := scanPrice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeletePrice removes one price observation of the household.
func DeletePrice(ctx context.Context, q Querier, householdID, id string) error {
	return affected(q.ExecContext(ctx, `DELETE FROM ingredient_prices WHERE id = ? AND household_id = ?`, id, householdID))
}

// NutritionEntry is per-100-g data for an ingredient. HouseholdID is
// empty for instance-wide data.
type NutritionEntry struct {
	HouseholdID  string
	IngredientID string
	estimate.Nutrition
	UpdatedBy string
	UpdatedAt time.Time
}

var nutrientCols = []string{"kcal", "protein_g", "fat_g", "carbs_g", "sugar_g", "fiber_g", "salt_g"}

// UpsertNutrition stores data for an ingredient (instance-wide with an
// empty household ID).
func UpsertNutrition(ctx context.Context, q Querier, n NutritionEntry) error {
	vals := make([]any, len(estimate.Nutrients))
	for i, k := range estimate.Nutrients {
		if v, ok := n.Per100g[k]; ok {
			vals[i] = v
		}
	}
	args := append([]any{n.HouseholdID, n.IngredientID}, vals...)
	args = append(args, n.Source, n.SourceRef, n.AsOf, n.UpdatedBy, ms(n.UpdatedAt))
	_, err := q.ExecContext(ctx, `INSERT INTO ingredient_nutrition (household_id, ingredient_id, kcal, protein_g, fat_g, carbs_g, sugar_g, fiber_g, salt_g,
			source, source_ref, as_of, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?)
		ON CONFLICT (household_id, ingredient_id) DO UPDATE SET kcal = excluded.kcal, protein_g = excluded.protein_g, fat_g = excluded.fat_g,
			carbs_g = excluded.carbs_g, sugar_g = excluded.sugar_g, fiber_g = excluded.fiber_g, salt_g = excluded.salt_g,
			source = excluded.source, source_ref = excluded.source_ref, as_of = excluded.as_of,
			updated_by = excluded.updated_by, updated_at = excluded.updated_at`, args...)
	return err
}

// DeleteNutrition removes the household's own data for an ingredient.
func DeleteNutrition(ctx context.Context, q Querier, householdID, ingredientID string) error {
	return affected(q.ExecContext(ctx, `DELETE FROM ingredient_nutrition WHERE household_id = ? AND ingredient_id = ?`, householdID, ingredientID))
}

// EffectiveNutrition returns, per ingredient, the household's data or
// else the instance-wide data.
func EffectiveNutrition(ctx context.Context, q Querier, householdID string) (map[string]NutritionEntry, error) {
	rows, err := q.QueryContext(ctx, `SELECT household_id, ingredient_id, kcal, protein_g, fat_g, carbs_g, sugar_g, fiber_g, salt_g,
			source, source_ref, as_of, COALESCE(updated_by, ''), updated_at
		FROM ingredient_nutrition WHERE household_id IN ('', ?) ORDER BY household_id`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]NutritionEntry{}
	for rows.Next() {
		var n NutritionEntry
		vals := make([]sql.NullFloat64, len(nutrientCols))
		dst := []any{&n.HouseholdID, &n.IngredientID}
		for i := range vals {
			dst = append(dst, &vals[i])
		}
		var u int64
		dst = append(dst, &n.Source, &n.SourceRef, &n.AsOf, &n.UpdatedBy, &u)
		if err := rows.Scan(dst...); err != nil {
			return nil, err
		}
		n.Per100g = map[string]float64{}
		for i, k := range estimate.Nutrients {
			if vals[i].Valid {
				n.Per100g[k] = vals[i].Float64
			}
		}
		n.Household, n.UpdatedAt = n.HouseholdID != "", fromMS(u)
		out[n.IngredientID] = n // household rows sort after '' and win
	}
	return out, rows.Err()
}

// DeleteIngredientData removes prices and nutrition of a custom
// ingredient that is being deleted.
func DeleteIngredientData(ctx context.Context, q Querier, householdID, ingredientID string) error {
	for _, stmt := range []string{`DELETE FROM ingredient_prices WHERE household_id = ? AND ingredient_id = ?`,
		`DELETE FROM ingredient_nutrition WHERE household_id = ? AND ingredient_id = ?`} {
		if _, err := q.ExecContext(ctx, stmt, householdID, ingredientID); err != nil {
			return err
		}
	}
	return nil
}
