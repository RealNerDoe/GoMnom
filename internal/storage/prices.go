// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"errors"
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
	Source     string // where the observation came from, e.g. a receipt
	EnteredVia string // AI app or service account; empty for a member
	CreatedBy  string
	CreatedAt  time.Time
}

// InsertPrice appends a price observation.
func InsertPrice(ctx context.Context, q Querier, p PriceEntry) error {
	_, err := q.ExecContext(ctx, `INSERT INTO ingredient_prices (id, household_id, ingredient_id, price_minor, currency, amount, unit, store,
			observed_on, source, entered_via, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?)`,
		p.ID, p.HouseholdID, p.IngredientID, p.Minor, p.Currency, p.Amount.RatString(), string(p.Unit), p.Store, p.ObservedOn,
		p.Source, p.EnteredVia, p.CreatedBy, ms(p.CreatedAt))
	return err
}

func scanPrice(row interface{ Scan(...any) error }) (PriceEntry, error) {
	var p PriceEntry
	var amount, unit string
	var c int64
	if err := row.Scan(&p.ID, &p.HouseholdID, &p.IngredientID, &p.Minor, &p.Currency, &amount, &unit, &p.Store, &p.ObservedOn,
		&p.Source, &p.EnteredVia, &p.CreatedBy, &c); err != nil {
		return p, notFound(err)
	}
	a, ok := new(big.Rat).SetString(amount)
	if !ok {
		return p, sql.ErrNoRows
	}
	p.Amount, p.Unit, p.CreatedAt = a, quantity.Unit(unit), fromMS(c)
	return p, nil
}

const priceCols = `id, household_id, ingredient_id, price_minor, currency, amount, unit, store, observed_on, source, entered_via,
	COALESCE(created_by, ''), created_at`

// GetPrice loads one observation of the household.
func GetPrice(ctx context.Context, q Querier, householdID, id string) (PriceEntry, error) {
	return scanPrice(q.QueryRowContext(ctx, `SELECT `+priceCols+` FROM ingredient_prices WHERE household_id = ? AND id = ?`, householdID, id))
}

// CurrentPrices returns the newest observation per ingredient of a
// household in the given currency (all currencies when empty).
func CurrentPrices(ctx context.Context, q Querier, householdID, currency string) (map[string]PriceEntry, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+priceCols+` FROM (
			SELECT *, row_number() OVER (PARTITION BY ingredient_id ORDER BY observed_on DESC, created_at DESC) AS n
			FROM ingredient_prices WHERE household_id = ? AND (? = '' OR currency = ?)) WHERE n = 1`, householdID, currency, currency)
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

// nutrientCols are the columns of estimate.Nutrients, in the same order.
var nutrientCols = []string{"kcal", "protein_g", "fat_g", "saturated_fat_g", "carbs_g", "sugar_g", "fiber_g", "salt_g"}

// UpsertNutrition stores data for an ingredient (instance-wide with an
// empty household ID).
func UpsertNutrition(ctx context.Context, q Querier, n NutritionEntry) error {
	vals := make([]any, len(estimate.Nutrients))
	for i, k := range estimate.Nutrients {
		if v, ok := n.Per100g[k]; ok {
			vals[i] = v
		}
	}
	basis := n.Basis
	if basis == "" {
		basis = estimate.BasisEstimated
	}
	args := append([]any{n.HouseholdID, n.IngredientID}, vals...)
	args = append(args, n.Source, n.SourceRef, n.AsOf, basis, n.EnteredVia, n.UpdatedBy, ms(n.UpdatedAt))
	_, err := q.ExecContext(ctx, `INSERT INTO ingredient_nutrition (household_id, ingredient_id, kcal, protein_g, fat_g, saturated_fat_g, carbs_g,
			sugar_g, fiber_g, salt_g, source, source_ref, as_of, basis, entered_via, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?)
		ON CONFLICT (household_id, ingredient_id) DO UPDATE SET kcal = excluded.kcal, protein_g = excluded.protein_g, fat_g = excluded.fat_g,
			saturated_fat_g = excluded.saturated_fat_g, carbs_g = excluded.carbs_g, sugar_g = excluded.sugar_g, fiber_g = excluded.fiber_g,
			salt_g = excluded.salt_g, source = excluded.source, source_ref = excluded.source_ref, as_of = excluded.as_of,
			basis = excluded.basis, entered_via = excluded.entered_via, updated_by = excluded.updated_by, updated_at = excluded.updated_at`, args...)
	return err
}

// DeleteNutrition removes the household's own data for an ingredient.
func DeleteNutrition(ctx context.Context, q Querier, householdID, ingredientID string) error {
	return affected(q.ExecContext(ctx, `DELETE FROM ingredient_nutrition WHERE household_id = ? AND ingredient_id = ?`, householdID, ingredientID))
}

// EffectiveNutrition returns, per ingredient, the household's data or
// else the instance-wide data.
func EffectiveNutrition(ctx context.Context, q Querier, householdID string) (map[string]NutritionEntry, error) {
	rows, err := q.QueryContext(ctx, `SELECT household_id, ingredient_id, kcal, protein_g, fat_g, saturated_fat_g, carbs_g, sugar_g, fiber_g, salt_g,
			source, source_ref, as_of, basis, entered_via, COALESCE(updated_by, ''), updated_at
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
		dst = append(dst, &n.Source, &n.SourceRef, &n.AsOf, &n.Basis, &n.EnteredVia, &n.UpdatedBy, &u)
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
		`DELETE FROM ingredient_nutrition WHERE household_id = ? AND ingredient_id = ?`,
		`DELETE FROM reference_prices WHERE household_id = ? AND ingredient_id = ?`} {
		if _, err := q.ExecContext(ctx, stmt, householdID, ingredientID); err != nil {
			return err
		}
	}
	return nil
}

// ReferencePrice is a household's researched or estimated price for an
// ingredient (ADR 0018); never part of the price history.
type ReferencePrice struct {
	HouseholdID  string
	IngredientID string
	estimate.Price
	Basis      string // researched or estimated
	Source     string
	SourceRef  string
	Region     string
	UpdatedBy  string
	EnteredVia string
	UpdatedAt  time.Time
}

const referenceCols = `household_id, ingredient_id, price_minor, currency, amount, unit, basis, source, source_ref, region, as_of,
	COALESCE(updated_by, ''), entered_via, updated_at`

func scanReference(row interface{ Scan(...any) error }) (ReferencePrice, error) {
	var r ReferencePrice
	var amount, unit string
	var u int64
	if err := row.Scan(&r.HouseholdID, &r.IngredientID, &r.Minor, &r.Currency, &amount, &unit, &r.Basis, &r.Source, &r.SourceRef,
		&r.Region, &r.ObservedOn, &r.UpdatedBy, &r.EnteredVia, &u); err != nil {
		return r, notFound(err)
	}
	a, ok := new(big.Rat).SetString(amount)
	if !ok {
		return r, sql.ErrNoRows
	}
	r.Amount, r.Unit, r.UpdatedAt, r.Kind = a, quantity.Unit(unit), fromMS(u), estimate.PriceReference
	return r, nil
}

// UpsertReferencePrice sets or replaces the household's reference price.
func UpsertReferencePrice(ctx context.Context, q Querier, r ReferencePrice) error {
	_, err := q.ExecContext(ctx, `INSERT INTO reference_prices (household_id, ingredient_id, price_minor, currency, amount, unit, basis, source,
			source_ref, region, as_of, updated_by, entered_via, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?)
		ON CONFLICT (household_id, ingredient_id) DO UPDATE SET price_minor = excluded.price_minor, currency = excluded.currency,
			amount = excluded.amount, unit = excluded.unit, basis = excluded.basis, source = excluded.source, source_ref = excluded.source_ref,
			region = excluded.region, as_of = excluded.as_of, updated_by = excluded.updated_by, entered_via = excluded.entered_via,
			updated_at = excluded.updated_at`,
		r.HouseholdID, r.IngredientID, r.Minor, r.Currency, r.Amount.RatString(), string(r.Unit), r.Basis, r.Source, r.SourceRef, r.Region,
		r.ObservedOn, r.UpdatedBy, r.EnteredVia, ms(r.UpdatedAt))
	return err
}

// GetReferencePrice loads the household's reference price of an ingredient.
func GetReferencePrice(ctx context.Context, q Querier, householdID, ingredientID string) (ReferencePrice, error) {
	return scanReference(q.QueryRowContext(ctx, `SELECT `+referenceCols+` FROM reference_prices WHERE household_id = ? AND ingredient_id = ?`,
		householdID, ingredientID))
}

// ReferencePrices returns the household's reference prices by ingredient
// in the given currency (all currencies when empty).
func ReferencePrices(ctx context.Context, q Querier, householdID, currency string) (map[string]ReferencePrice, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+referenceCols+` FROM reference_prices WHERE household_id = ? AND (? = '' OR currency = ?)`,
		householdID, currency, currency)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ReferencePrice{}
	for rows.Next() {
		r, err := scanReference(rows)
		if err != nil {
			return nil, err
		}
		out[r.IngredientID] = r
	}
	return out, rows.Err()
}

// DeleteReferencePrice removes the household's reference price.
func DeleteReferencePrice(ctx context.Context, q Querier, householdID, ingredientID string) error {
	return affected(q.ExecContext(ctx, `DELETE FROM reference_prices WHERE household_id = ? AND ingredient_id = ?`, householdID, ingredientID))
}

// HouseholdNutrition loads the household's own data of an ingredient.
func HouseholdNutrition(ctx context.Context, q Querier, householdID, ingredientID string) (NutritionEntry, error) {
	all, err := EffectiveNutrition(ctx, q, householdID)
	if err != nil {
		return NutritionEntry{}, err
	}
	n, ok := all[ingredientID]
	if !ok || n.HouseholdID != householdID {
		return NutritionEntry{}, ErrNotFound
	}
	return n, nil
}

// NutritionDigest returns the digest of the last synced bundled nutrition
// data; empty before the first sync.
func NutritionDigest(ctx context.Context, q Querier) (string, error) {
	var d string
	err := q.QueryRowContext(ctx, `SELECT nutrition_digest FROM catalog_state WHERE id = 1`).Scan(&d)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return d, err
}

// SetNutritionDigest records the digest of the synced bundled nutrition
// data. The catalog sync creates the row first.
func SetNutritionDigest(ctx context.Context, q Querier, digest string) error {
	return affected(q.ExecContext(ctx, `UPDATE catalog_state SET nutrition_digest = ? WHERE id = 1`, digest))
}

// InstanceNutritionVia maps each ingredient with instance-wide nutrition
// data to who entered it ("operator", "bundled").
func InstanceNutritionVia(ctx context.Context, q Querier) (map[string]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT ingredient_id, entered_via FROM ingredient_nutrition WHERE household_id = ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, via string
		if err := rows.Scan(&id, &via); err != nil {
			return nil, err
		}
		out[id] = via
	}
	return out, rows.Err()
}
