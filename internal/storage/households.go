// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Household row. Profile is the raw JSON; the household package validates it.
type Household struct {
	ID        string
	Name      string
	Timezone  string
	Profile   json.RawMessage
	Version   int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Membership joins a user and a household. Allergens and
// ExcludedIngredients belong to the account (ADR 0012); they are read with
// the membership because every rule check needs them per household.
type Membership struct {
	HouseholdID         string
	UserID              string
	Role                string
	Allergens           []string
	ExcludedIngredients []string
	CreatedAt           time.Time
}

// MemberView is a membership with user details for listings.
type MemberView struct {
	Membership
	DisplayName string
	Email       string
}

// HouseholdSummary is a household as seen by one member.
type HouseholdSummary struct {
	ID   string
	Name string
	Role string
}

const householdCols = `id, name, timezone, profile, version, created_at, updated_at`

func scanHousehold(row interface{ Scan(...any) error }) (Household, error) {
	var h Household
	var profile string
	var c, u int64
	if err := row.Scan(&h.ID, &h.Name, &h.Timezone, &profile, &h.Version, &c, &u); err != nil {
		return h, notFound(err)
	}
	h.Profile, h.CreatedAt, h.UpdatedAt = json.RawMessage(profile), fromMS(c), fromMS(u)
	return h, nil
}

// InsertHousehold creates a household (version 1).
func InsertHousehold(ctx context.Context, q Querier, h Household) error {
	_, err := q.ExecContext(ctx, `INSERT INTO households (id, name, timezone, profile, version, created_at, updated_at)
		VALUES (?, ?, ?, ?, 1, ?, ?)`, h.ID, h.Name, h.Timezone, string(h.Profile), ms(h.CreatedAt), ms(h.UpdatedAt))
	return err
}

// GetHousehold loads a household by ID. Callers must have checked membership.
func GetHousehold(ctx context.Context, q Querier, id string) (Household, error) {
	return scanHousehold(q.QueryRowContext(ctx, `SELECT `+householdCols+` FROM households WHERE id = ?`, id))
}

// UpdateHousehold writes name, timezone and profile if the stored version
// still equals expectedVersion; otherwise it returns ErrConflict.
func UpdateHousehold(ctx context.Context, q Querier, h Household, expectedVersion int64, now time.Time) (int64, error) {
	r, err := q.ExecContext(ctx, `UPDATE households SET name = ?, timezone = ?, profile = ?, version = version + 1, updated_at = ?
		WHERE id = ? AND version = ?`, h.Name, h.Timezone, string(h.Profile), ms(now), h.ID, expectedVersion)
	if err := affected(r, err); err != nil {
		if errors.Is(err, ErrNotFound) {
			return 0, ErrConflict
		}
		return 0, err
	}
	return expectedVersion + 1, nil
}

// DeleteHousehold removes a household with all memberships (cascade).
func DeleteHousehold(ctx context.Context, q Querier, id string) error {
	// The full-text index is a virtual table without foreign keys.
	if _, err := q.ExecContext(ctx, `DELETE FROM recipe_search WHERE recipe_id IN (SELECT id FROM recipes WHERE household_id = ?)`, id); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM outbox WHERE household_id = ?`, id); err != nil {
		return err
	}
	// Nutrition rows have no foreign key ('' marks instance-wide data).
	if _, err := q.ExecContext(ctx, `DELETE FROM ingredient_nutrition WHERE household_id = ?`, id); err != nil {
		return err
	}
	r, err := q.ExecContext(ctx, `DELETE FROM households WHERE id = ?`, id)
	return affected(r, err)
}

// InsertMembership adds a user to a household. Non-empty allergens or
// exclusions replace the account's (used when creating accounts).
func InsertMembership(ctx context.Context, q Querier, m Membership) error {
	_, err := q.ExecContext(ctx, `INSERT INTO memberships (household_id, user_id, role, created_at) VALUES (?, ?, ?, ?)`,
		m.HouseholdID, m.UserID, m.Role, ms(m.CreatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil || len(m.Allergens)+len(m.ExcludedIngredients) == 0 {
		return err
	}
	return SetUserDiet(ctx, q, m.UserID, m.Allergens, m.ExcludedIngredients)
}

const membershipCols = `m.household_id, m.user_id, m.role, u.allergens, u.excluded_ingredients, m.created_at`

func scanDiet(m *Membership, allergens, excluded string) error {
	if err := json.Unmarshal([]byte(allergens), &m.Allergens); err != nil {
		return err
	}
	return json.Unmarshal([]byte(excluded), &m.ExcludedIngredients)
}

// GetMembership returns the membership of userID in householdID or
// ErrNotFound. This is the central tenant check.
func GetMembership(ctx context.Context, q Querier, householdID, userID string) (Membership, error) {
	var m Membership
	var allergens, excluded string
	var c int64
	err := q.QueryRowContext(ctx, `SELECT `+membershipCols+` FROM memberships m JOIN users u ON u.id = m.user_id
		WHERE m.household_id = ? AND m.user_id = ?`, householdID, userID).Scan(&m.HouseholdID, &m.UserID, &m.Role, &allergens, &excluded, &c)
	if err != nil {
		return m, notFound(err)
	}
	m.CreatedAt = fromMS(c)
	return m, scanDiet(&m, allergens, excluded)
}

// ListMembers returns all members of a household ordered by join time.
func ListMembers(ctx context.Context, q Querier, householdID string) ([]MemberView, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+membershipCols+`, u.display_name, u.email
		FROM memberships m JOIN users u ON u.id = m.user_id WHERE m.household_id = ? ORDER BY m.created_at, u.display_name`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemberView
	for rows.Next() {
		var v MemberView
		var allergens, excluded string
		var c int64
		if err := rows.Scan(&v.HouseholdID, &v.UserID, &v.Role, &allergens, &excluded, &c, &v.DisplayName, &v.Email); err != nil {
			return nil, err
		}
		v.CreatedAt = fromMS(c)
		if err := scanDiet(&v.Membership, allergens, excluded); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetUserDiet returns the account's allergens and excluded ingredients.
func GetUserDiet(ctx context.Context, q Querier, userID string) (allergens, excluded []string, err error) {
	var a, e string
	if err := q.QueryRowContext(ctx, `SELECT allergens, excluded_ingredients FROM users WHERE id = ?`, userID).Scan(&a, &e); err != nil {
		return nil, nil, notFound(err)
	}
	var m Membership
	err = scanDiet(&m, a, e)
	return nonNil(m.Allergens), nonNil(m.ExcludedIngredients), err
}

// SetUserDiet stores the account's allergens and excluded ingredients.
func SetUserDiet(ctx context.Context, q Querier, userID string, allergens, excluded []string) error {
	a, err := json.Marshal(nonNil(allergens))
	if err != nil {
		return err
	}
	e, err := json.Marshal(nonNil(excluded))
	if err != nil {
		return err
	}
	return affected(q.ExecContext(ctx, `UPDATE users SET allergens = ?, excluded_ingredients = ? WHERE id = ?`, string(a), string(e), userID))
}

// CountOwners returns the number of owners of a household.
func CountOwners(ctx context.Context, q Querier, householdID string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM memberships WHERE household_id = ? AND role = 'owner'`, householdID).Scan(&n)
	return n, err
}

// UpdateMembership changes the role and the account's allergens and
// exclusions as given.
func UpdateMembership(ctx context.Context, q Querier, m Membership) error {
	if err := affected(q.ExecContext(ctx, `UPDATE memberships SET role = ? WHERE household_id = ? AND user_id = ?`,
		m.Role, m.HouseholdID, m.UserID)); err != nil {
		return err
	}
	return SetUserDiet(ctx, q, m.UserID, m.Allergens, m.ExcludedIngredients)
}

// DeleteMembership removes a user from a household.
func DeleteMembership(ctx context.Context, q Querier, householdID, userID string) error {
	r, err := q.ExecContext(ctx, `DELETE FROM memberships WHERE household_id = ? AND user_id = ?`, householdID, userID)
	return affected(r, err)
}

// ListUserHouseholds returns the households of a user, by name.
func ListUserHouseholds(ctx context.Context, q Querier, userID string) ([]HouseholdSummary, error) {
	rows, err := q.QueryContext(ctx, `SELECT h.id, h.name, m.role FROM memberships m JOIN households h ON h.id = m.household_id
		WHERE m.user_id = ? ORDER BY h.name, h.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HouseholdSummary{}
	for rows.Next() {
		var s HouseholdSummary
		if err := rows.Scan(&s.ID, &s.Name, &s.Role); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// AuditEvent is one entry of the audit log.
type AuditEvent struct {
	ID          string
	HouseholdID string // empty for account-level events
	ActorUserID string
	Action      string
	TargetType  string
	TargetID    string
	Result      string
	Details     map[string]any
	CreatedAt   time.Time
}

// InsertAudit appends an audit event. Details must never contain secrets.
func InsertAudit(ctx context.Context, q Querier, e AuditEvent) error {
	if e.ID == "" {
		e.ID = NewID()
	}
	if e.Result == "" {
		e.Result = "success"
	}
	details, err := json.Marshal(e.Details)
	if err != nil {
		return err
	}
	if e.Details == nil {
		details = []byte("{}")
	}
	var household any
	if e.HouseholdID != "" {
		household = e.HouseholdID
	}
	_, err = q.ExecContext(ctx, `INSERT INTO audit_events (id, household_id, actor_user_id, action, target_type, target_id, result, details, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, e.ID, household, e.ActorUserID, e.Action, e.TargetType, e.TargetID, e.Result, string(details), ms(e.CreatedAt))
	return err
}

// ListAudit returns events of a household, newest first, after the cursor
// (an event ID; empty for the first page).
func ListAudit(ctx context.Context, q Querier, householdID, before string, limit int) ([]AuditEvent, error) {
	query := `SELECT id, household_id, actor_user_id, action, target_type, target_id, result, details, created_at
		FROM audit_events WHERE household_id = ?`
	args := []any{householdID}
	if before != "" {
		query += ` AND id < ?`
		args = append(args, before)
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEvent
	for rows.Next() {
		var e AuditEvent
		var details string
		var c int64
		if err := rows.Scan(&e.ID, &e.HouseholdID, &e.ActorUserID, &e.Action, &e.TargetType, &e.TargetID, &e.Result, &details, &c); err != nil {
			return nil, err
		}
		e.CreatedAt = fromMS(c)
		if err := json.Unmarshal([]byte(details), &e.Details); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
