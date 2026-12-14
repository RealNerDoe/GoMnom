// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"time"
)

// ShoppingList is the header of a week's list.
type ShoppingList struct {
	HouseholdID string
	Week        string
	PlanVersion int
	Summary     json.RawMessage
	Version     int64
	ComputedAt  time.Time
	UpdatedAt   time.Time
	Stale       bool // to be computed again on the next read
}

// ShoppingItem is one row of a list.
type ShoppingItem struct {
	ID           string
	HouseholdID  string
	Week         string
	Key          string
	IngredientID string
	Name         string
	Category     string
	Unit         string
	Computed     json.RawMessage // nil for manual items
	Manual       bool
	Amount       string
	Checked      bool
	CheckedBy    string
	CheckedAt    *time.Time
	CheckedBuy   string
	Conflict     bool
	Obsolete     bool
	Stocked      string // amount booked into the pantry while obsolete; empty if none
	Store        string // where to buy it this week (ADR 0019)
	ProductNote  string // e.g. product and price found by the AI app
	Version      int64
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// UpsertShoppingList creates the header or records a new computation; it
// bumps the list version.
func UpsertShoppingList(ctx context.Context, q Querier, hh, week string, planVersion int, summary json.RawMessage, now time.Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO shopping_lists (household_id, week, plan_version, summary, version, computed_at, updated_at)
		VALUES (?, ?, ?, ?, 1, ?, ?)
		ON CONFLICT (household_id, week) DO UPDATE SET plan_version = excluded.plan_version, summary = excluded.summary,
			version = shopping_lists.version + 1, computed_at = excluded.computed_at, updated_at = excluded.updated_at, stale = 0`,
		hh, week, planVersion, string(summary), ms(now), ms(now))
	return err
}

// BumpShoppingList records a change to items and returns the new version.
func BumpShoppingList(ctx context.Context, q Querier, hh, week string, now time.Time) (int64, error) {
	var v int64
	err := q.QueryRowContext(ctx, `UPDATE shopping_lists SET version = version + 1, updated_at = ? WHERE household_id = ? AND week = ? RETURNING version`,
		ms(now), hh, week).Scan(&v)
	return v, notFound(err)
}

// GetShoppingList loads a list header.
func GetShoppingList(ctx context.Context, q Querier, hh, week string) (ShoppingList, error) {
	var l ShoppingList
	var summary string
	var c, u int64
	var stale int
	err := q.QueryRowContext(ctx, `SELECT household_id, week, plan_version, summary, version, computed_at, updated_at, stale
		FROM shopping_lists WHERE household_id = ? AND week = ?`, hh, week).Scan(&l.HouseholdID, &l.Week, &l.PlanVersion, &summary, &l.Version, &c, &u, &stale)
	if err != nil {
		return l, notFound(err)
	}
	l.Summary, l.ComputedAt, l.UpdatedAt, l.Stale = json.RawMessage(summary), fromMS(c), fromMS(u), stale == 1
	return l, nil
}

// ShoppingWeeks lists the weeks with a list from week on.
func ShoppingWeeks(ctx context.Context, q Querier, hh, fromWeek string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT week FROM shopping_lists WHERE household_id = ? AND week >= ? ORDER BY week`, hh, fromWeek)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var w string
		if err := rows.Scan(&w); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

const itemCols = `id, household_id, week, key, COALESCE(ingredient_id, ''), name, category, unit, computed, manual, amount, checked,
	COALESCE(checked_by, ''), checked_at, COALESCE(checked_buy, ''), conflict, obsolete, stocked, store, product_note, version, created_at, updated_at`

func scanItem(row interface{ Scan(...any) error }) (ShoppingItem, error) {
	var it ShoppingItem
	var computed sql.NullString
	var manual, checked, conflict, obsolete int
	var checkedAt sql.NullInt64
	var c, u int64
	if err := row.Scan(&it.ID, &it.HouseholdID, &it.Week, &it.Key, &it.IngredientID, &it.Name, &it.Category, &it.Unit, &computed, &manual,
		&it.Amount, &checked, &it.CheckedBy, &checkedAt, &it.CheckedBuy, &conflict, &obsolete, &it.Stocked, &it.Store, &it.ProductNote, &it.Version, &c, &u); err != nil {
		return it, notFound(err)
	}
	if computed.Valid {
		it.Computed = json.RawMessage(computed.String)
	}
	it.Manual, it.Checked, it.Conflict, it.Obsolete = manual == 1, checked == 1, conflict == 1, obsolete == 1
	it.CheckedAt, it.CreatedAt, it.UpdatedAt = optTime(checkedAt), fromMS(c), fromMS(u)
	return it, nil
}

// ListShoppingItems returns the items of a week's list.
func ListShoppingItems(ctx context.Context, q Querier, hh, week string) ([]ShoppingItem, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+itemCols+` FROM shopping_items WHERE household_id = ? AND week = ? ORDER BY created_at, id`, hh, week)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ShoppingItem
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// GetShoppingItem loads one item of a household.
func GetShoppingItem(ctx context.Context, q Querier, hh, id string) (ShoppingItem, error) {
	return scanItem(q.QueryRowContext(ctx, `SELECT `+itemCols+` FROM shopping_items WHERE household_id = ? AND id = ?`, hh, id))
}

// InsertShoppingItem stores a new item (version 1).
func InsertShoppingItem(ctx context.Context, q Querier, it ShoppingItem) error {
	var computed any
	if it.Computed != nil {
		computed = string(it.Computed)
	}
	_, err := q.ExecContext(ctx, `INSERT INTO shopping_items (id, household_id, week, key, ingredient_id, name, category, unit, computed, manual, amount,
			checked, conflict, obsolete, version, created_at, updated_at)
		VALUES (?, ?, ?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?, ?, 0, 0, 0, 1, ?, ?)`,
		it.ID, it.HouseholdID, it.Week, it.Key, it.IngredientID, it.Name, it.Category, it.Unit, computed, boolInt(it.Manual), it.Amount, ms(it.CreatedAt), ms(it.UpdatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// SaveShoppingItem writes all mutable fields of an item if its version is
// still expected; the version is bumped. ErrConflict otherwise.
func SaveShoppingItem(ctx context.Context, q Querier, it ShoppingItem, expected int64, now time.Time) error {
	var computed, checkedAt any
	if it.Computed != nil {
		computed = string(it.Computed)
	}
	if it.CheckedAt != nil {
		checkedAt = ms(*it.CheckedAt)
	}
	res, err := q.ExecContext(ctx, `UPDATE shopping_items SET name = ?, category = ?, unit = ?, computed = ?, amount = ?, checked = ?,
			checked_by = NULLIF(?, ''), checked_at = ?, checked_buy = NULLIF(?, ''), conflict = ?, obsolete = ?, stocked = ?, store = ?, product_note = ?,
			version = version + 1, updated_at = ?
		WHERE id = ? AND household_id = ? AND version = ?`,
		it.Name, it.Category, it.Unit, computed, it.Amount, boolInt(it.Checked), it.CheckedBy, checkedAt, it.CheckedBuy,
		boolInt(it.Conflict), boolInt(it.Obsolete), it.Stocked, it.Store, it.ProductNote, ms(now), it.ID, it.HouseholdID, expected)
	if err := affected(res, err); err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrConflict
		}
		return err
	}
	return nil
}

// DeleteShoppingItem removes an item.
func DeleteShoppingItem(ctx context.Context, q Querier, hh, id string) error {
	return affected(q.ExecContext(ctx, `DELETE FROM shopping_items WHERE household_id = ? AND id = ?`, hh, id))
}

// PantryItem is the stock of an ingredient in one unit.
type PantryItem struct {
	HouseholdID  string
	IngredientID string
	Unit         string
	Amount       *big.Rat
	MinAmount    *big.Rat
	Version      int64
	UpdatedBy    string
	UpdatedAt    time.Time
}

// ListPantry returns the household's stock.
func ListPantry(ctx context.Context, q Querier, hh string) ([]PantryItem, error) {
	rows, err := q.QueryContext(ctx, `SELECT household_id, ingredient_id, unit, amount, min_amount, version, COALESCE(updated_by, ''), updated_at
		FROM pantry_items WHERE household_id = ? ORDER BY ingredient_id, unit`, hh)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PantryItem
	for rows.Next() {
		p, err := scanPantry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func scanPantry(row interface{ Scan(...any) error }) (PantryItem, error) {
	var p PantryItem
	var amount string
	var minAmount sql.NullString
	var u int64
	if err := row.Scan(&p.HouseholdID, &p.IngredientID, &p.Unit, &amount, &minAmount, &p.Version, &p.UpdatedBy, &u); err != nil {
		return p, notFound(err)
	}
	var err error
	if p.Amount, err = textRat(sql.NullString{String: amount, Valid: true}); err != nil {
		return p, err
	}
	if p.MinAmount, err = textRat(minAmount); err != nil {
		return p, err
	}
	p.UpdatedAt = fromMS(u)
	return p, nil
}

// GetPantryItem loads one stock entry.
func GetPantryItem(ctx context.Context, q Querier, hh, ingredientID, unit string) (PantryItem, error) {
	return scanPantry(q.QueryRowContext(ctx, `SELECT household_id, ingredient_id, unit, amount, min_amount, version, COALESCE(updated_by, ''), updated_at
		FROM pantry_items WHERE household_id = ? AND ingredient_id = ? AND unit = ?`, hh, ingredientID, unit))
}

// PutPantryItem sets the stock (creating it if needed).
func PutPantryItem(ctx context.Context, q Querier, p PantryItem, now time.Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO pantry_items (household_id, ingredient_id, unit, amount, min_amount, version, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, 1, NULLIF(?, ''), ?)
		ON CONFLICT (household_id, ingredient_id, unit) DO UPDATE SET amount = excluded.amount, min_amount = excluded.min_amount,
			version = pantry_items.version + 1, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		p.HouseholdID, p.IngredientID, p.Unit, p.Amount.RatString(), ratText(p.MinAmount), p.UpdatedBy, ms(now))
	return err
}

// DeletePantryItem removes a stock entry.
func DeletePantryItem(ctx context.Context, q Querier, hh, ingredientID, unit string) error {
	return affected(q.ExecContext(ctx, `DELETE FROM pantry_items WHERE household_id = ? AND ingredient_id = ? AND unit = ?`, hh, ingredientID, unit))
}

// LogPantry appends a stock change.
func LogPantry(ctx context.Context, q Querier, hh, ingredientID, unit string, delta *big.Rat, reason, ref, userID string, now time.Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO pantry_log (id, household_id, ingredient_id, unit, delta, reason, ref, user_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?)`, NewID(), hh, ingredientID, unit, delta.RatString(), reason, ref, userID, ms(now))
	return err
}

// MarkCooked records a cooking once; ErrConflict if it was recorded.
func MarkCooked(ctx context.Context, q Querier, hh, week string, slot int, userID string, now time.Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO cooked (household_id, week, slot_index, cooked_by, cooked_at) VALUES (?, ?, ?, NULLIF(?, ''), ?)`,
		hh, week, slot, userID, ms(now))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// CookedSlots returns the slots of a week that were cooked.
func CookedSlots(ctx context.Context, q Querier, hh, week string) (map[int]time.Time, error) {
	rows, err := q.QueryContext(ctx, `SELECT slot_index, cooked_at FROM cooked WHERE household_id = ? AND week = ?`, hh, week)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]time.Time{}
	for rows.Next() {
		var s int
		var at int64
		if err := rows.Scan(&s, &at); err != nil {
			return nil, err
		}
		out[s] = fromMS(at)
	}
	return out, rows.Err()
}
