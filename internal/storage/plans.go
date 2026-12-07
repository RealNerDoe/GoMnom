// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"encoding/json"
	"time"
)

// MealPlan is one version of a week's plan.
type MealPlan struct {
	ID          string
	HouseholdID string
	CycleID     string
	Week        string
	Version     int
	Plan        json.RawMessage
	Reason      string
	CreatedBy   string
	CreatedAt   time.Time
}

// InsertMealPlan stores a plan version; ErrConflict if it exists.
func InsertMealPlan(ctx context.Context, q Querier, p MealPlan) error {
	_, err := q.ExecContext(ctx, `INSERT INTO meal_plans (id, household_id, cycle_id, week, version, plan, reason, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?)`,
		p.ID, p.HouseholdID, p.CycleID, p.Week, p.Version, string(p.Plan), p.Reason, p.CreatedBy, ms(p.CreatedAt))
	if isUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

const mealPlanCols = `id, household_id, cycle_id, week, version, plan, reason, COALESCE(created_by, ''), created_at`

func scanMealPlan(row interface{ Scan(...any) error }) (MealPlan, error) {
	var p MealPlan
	var plan string
	var c int64
	if err := row.Scan(&p.ID, &p.HouseholdID, &p.CycleID, &p.Week, &p.Version, &plan, &p.Reason, &p.CreatedBy, &c); err != nil {
		return p, notFound(err)
	}
	p.Plan, p.CreatedAt = json.RawMessage(plan), fromMS(c)
	return p, nil
}

// GetMealPlan loads a version of a week's plan (0 = latest).
func GetMealPlan(ctx context.Context, q Querier, householdID, week string, version int) (MealPlan, error) {
	if version == 0 {
		return scanMealPlan(q.QueryRowContext(ctx, `SELECT `+mealPlanCols+` FROM meal_plans WHERE household_id = ? AND week = ?
			ORDER BY version DESC LIMIT 1`, householdID, week))
	}
	return scanMealPlan(q.QueryRowContext(ctx, `SELECT `+mealPlanCols+` FROM meal_plans WHERE household_id = ? AND week = ? AND version = ?`,
		householdID, week, version))
}

// ListMealPlanVersions returns the versions of a week's plan without
// their content, newest first.
func ListMealPlanVersions(ctx context.Context, q Querier, householdID, week string) ([]MealPlan, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, household_id, cycle_id, week, version, '{}', reason, COALESCE(created_by, ''), created_at
		FROM meal_plans WHERE household_id = ? AND week = ? ORDER BY version DESC`, householdID, week)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MealPlan
	for rows.Next() {
		p, err := scanMealPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// LatestMealPlans returns the latest plan version of every week from
// fromWeek to toWeek (inclusive) of a household.
func LatestMealPlans(ctx context.Context, q Querier, householdID, fromWeek, toWeek string) ([]MealPlan, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+mealPlanCols+` FROM meal_plans p
		WHERE household_id = ? AND week BETWEEN ? AND ?
		AND version = (SELECT max(version) FROM meal_plans x WHERE x.cycle_id = p.cycle_id) ORDER BY week`, householdID, fromWeek, toWeek)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MealPlan
	for rows.Next() {
		p, err := scanMealPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Absence is a member not eating at home on a day.
type Absence struct {
	UserID      string
	DisplayName string
	Day         string
}

// SetAbsence adds or removes an absence.
func SetAbsence(ctx context.Context, q Querier, householdID, userID, day string, absent bool, now time.Time) error {
	if !absent {
		_, err := q.ExecContext(ctx, `DELETE FROM absences WHERE household_id = ? AND user_id = ? AND day = ?`, householdID, userID, day)
		return err
	}
	_, err := q.ExecContext(ctx, `INSERT INTO absences (household_id, user_id, day, created_at) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		householdID, userID, day, ms(now))
	return err
}

// ListAbsences returns the absences of members between two days (inclusive).
func ListAbsences(ctx context.Context, q Querier, householdID, from, to string) ([]Absence, error) {
	rows, err := q.QueryContext(ctx, `SELECT a.user_id, u.display_name, a.day FROM absences a
		JOIN memberships m ON m.household_id = a.household_id AND m.user_id = a.user_id
		JOIN users u ON u.id = a.user_id
		WHERE a.household_id = ? AND a.day BETWEEN ? AND ? ORDER BY a.day, u.display_name`, householdID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Absence
	for rows.Next() {
		var a Absence
		if err := rows.Scan(&a.UserID, &a.DisplayName, &a.Day); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
