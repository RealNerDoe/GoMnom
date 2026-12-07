// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// AISettings is a household's opt-in for AI. A household without a row
// has the defaults: off.
type AISettings struct {
	HouseholdID     string
	Enabled         bool
	BudgetCents     int
	RecipesPerCycle int
	Version         int64 // 0: never saved
	UpdatedBy       string
	UpdatedAt       time.Time
}

// Defaults for households that never saved AI settings.
const (
	DefaultAIBudgetCents     = 200
	DefaultAIRecipesPerCycle = 2
)

// GetAISettings loads the settings or the defaults.
func GetAISettings(ctx context.Context, q Querier, hh string) (AISettings, error) {
	s := AISettings{HouseholdID: hh, BudgetCents: DefaultAIBudgetCents, RecipesPerCycle: DefaultAIRecipesPerCycle}
	var enabled int
	var by sql.NullString
	var u int64
	err := q.QueryRowContext(ctx, `SELECT enabled, budget_cents, recipes_per_cycle, version, updated_by, updated_at FROM ai_settings WHERE household_id = ?`, hh).
		Scan(&enabled, &s.BudgetCents, &s.RecipesPerCycle, &s.Version, &by, &u)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.Enabled, s.UpdatedBy, s.UpdatedAt = enabled == 1, by.String, fromMS(u)
	return s, nil
}

// SaveAISettings writes the settings if the stored version is still
// expected (0 for none); it returns the new version or ErrConflict.
func SaveAISettings(ctx context.Context, q Querier, s AISettings, expected int64, now time.Time) (int64, error) {
	enabled := 0
	if s.Enabled {
		enabled = 1
	}
	var res sql.Result
	var err error
	if expected == 0 {
		res, err = q.ExecContext(ctx, `INSERT INTO ai_settings (household_id, enabled, budget_cents, recipes_per_cycle, version, updated_by, updated_at)
			VALUES (?, ?, ?, ?, 1, ?, ?) ON CONFLICT (household_id) DO NOTHING`,
			s.HouseholdID, enabled, s.BudgetCents, s.RecipesPerCycle, nullString(s.UpdatedBy), ms(now))
	} else {
		res, err = q.ExecContext(ctx, `UPDATE ai_settings SET enabled = ?, budget_cents = ?, recipes_per_cycle = ?, version = version + 1,
			updated_by = ?, updated_at = ? WHERE household_id = ? AND version = ?`,
			enabled, s.BudgetCents, s.RecipesPerCycle, nullString(s.UpdatedBy), ms(now), s.HouseholdID, expected)
	}
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrConflict
	}
	return expected + 1, nil
}

func nullString(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

// AI job states.
const (
	JobPending   = "pending"
	JobLeased    = "leased"
	JobCompleted = "completed"
	JobFailed    = "failed"
	JobExpired   = "expired"
	JobCanceled  = "canceled"
)

// LeasedByInternal marks jobs held by the internal provider worker.
const LeasedByInternal = "internal"

// AIJob is a unit of work for an agent or the internal worker.
type AIJob struct {
	ID             string
	HouseholdID    string
	Kind           string
	Subject        string
	Status         string
	SchemaVersion  int
	Input          json.RawMessage
	Attempts       int
	MaxAttempts    int
	Corrections    int
	LeaseHash      string
	LeaseExpiresAt *time.Time
	LeasedBy       string
	DeadlineAt     time.Time
	Result         json.RawMessage
	ProducedBy     string
	Error          string
	Resolution     string
	ResolvedBy     string
	CompletedAt    *time.Time
	Version        int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Open reports whether the job still waits for a result.
func (j AIJob) Open() bool { return j.Status == JobPending || j.Status == JobLeased }

const jobCols = `id, household_id, kind, subject, status, schema_version, input, attempts, max_attempts, corrections,
	COALESCE(lease_hash, ''), lease_expires_at, leased_by, deadline_at, result, produced_by, error, resolution, COALESCE(resolved_by, ''),
	completed_at, version, created_at, updated_at`

func scanJob(row interface{ Scan(...any) error }) (AIJob, error) {
	var j AIJob
	var input string
	var result sql.NullString
	var lease, completed sql.NullInt64
	var deadline, c, u int64
	if err := row.Scan(&j.ID, &j.HouseholdID, &j.Kind, &j.Subject, &j.Status, &j.SchemaVersion, &input, &j.Attempts, &j.MaxAttempts,
		&j.Corrections, &j.LeaseHash, &lease, &j.LeasedBy, &deadline, &result, &j.ProducedBy, &j.Error, &j.Resolution, &j.ResolvedBy, &completed,
		&j.Version, &c, &u); err != nil {
		return j, notFound(err)
	}
	j.Input = json.RawMessage(input)
	if result.Valid {
		j.Result = json.RawMessage(result.String)
	}
	j.LeaseExpiresAt, j.CompletedAt = optTime(lease), optTime(completed)
	j.DeadlineAt, j.CreatedAt, j.UpdatedAt = fromMS(deadline), fromMS(c), fromMS(u)
	return j, nil
}

func optMS(t *time.Time) sql.NullInt64 {
	if t == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: ms(*t), Valid: true}
}

func optJSON(v json.RawMessage) sql.NullString {
	return sql.NullString{String: string(v), Valid: v != nil}
}

// InsertAIJob stores a new job; ErrConflict when one for the same kind
// and subject exists.
func InsertAIJob(ctx context.Context, q Querier, j AIJob) error {
	_, err := q.ExecContext(ctx, `INSERT INTO ai_jobs (id, household_id, kind, subject, status, schema_version, input, max_attempts,
		deadline_at, version, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`,
		j.ID, j.HouseholdID, j.Kind, j.Subject, JobPending, j.SchemaVersion, string(j.Input), j.MaxAttempts, ms(j.DeadlineAt),
		ms(j.CreatedAt), ms(j.CreatedAt))
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrConflict
	}
	return err
}

// GetAIJob loads a job.
func GetAIJob(ctx context.Context, q Querier, id string) (AIJob, error) {
	return scanJob(q.QueryRowContext(ctx, `SELECT `+jobCols+` FROM ai_jobs WHERE id = ?`, id))
}

// FindAIJob loads the job of a kind and subject.
func FindAIJob(ctx context.Context, q Querier, kind, subject string) (AIJob, error) {
	return scanJob(q.QueryRowContext(ctx, `SELECT `+jobCols+` FROM ai_jobs WHERE kind = ? AND subject = ?`, kind, subject))
}

// ClaimFilter selects which jobs a worker may take.
type ClaimFilter struct {
	HouseholdID string   // agents: their own household; empty for the internal worker
	Kinds       []string // empty: all
	OptedIn     bool     // only households with AI enabled (internal worker)
}

// ClaimAIJob leases the oldest available job: pending, or leased with an
// expired lease. Each claim counts as an attempt. ErrNotFound if none.
func ClaimAIJob(ctx context.Context, q Querier, f ClaimFilter, leasedBy, leaseHash string, until, now time.Time) (AIJob, error) {
	where := []string{`(j.status = 'pending' OR (j.status = 'leased' AND j.lease_expires_at <= ?))`, `j.attempts < j.max_attempts`, `j.deadline_at > ?`}
	args := []any{ms(now), ms(now)}
	if f.HouseholdID != "" {
		where = append(where, `j.household_id = ?`)
		args = append(args, f.HouseholdID)
	}
	if len(f.Kinds) > 0 {
		where = append(where, `j.kind IN (?`+strings.Repeat(", ?", len(f.Kinds)-1)+`)`)
		for _, k := range f.Kinds {
			args = append(args, k)
		}
	}
	if f.OptedIn {
		where = append(where, `EXISTS (SELECT 1 FROM ai_settings s WHERE s.household_id = j.household_id AND s.enabled = 1)`)
	}
	query := `UPDATE ai_jobs SET status = 'leased', attempts = attempts + 1, corrections = 0, lease_hash = ?, lease_expires_at = ?,
		leased_by = ?, version = version + 1, updated_at = ?
		WHERE id = (SELECT j.id FROM ai_jobs j WHERE ` + strings.Join(where, " AND ") + ` ORDER BY j.created_at, j.id LIMIT 1)
		RETURNING ` + jobCols
	return scanJob(q.QueryRowContext(ctx, query, append([]any{leaseHash, ms(until), leasedBy, ms(now)}, args...)...))
}

// SaveAIJob writes the mutable fields of a job if its version is still
// j.Version; it bumps the version. ErrConflict otherwise.
func SaveAIJob(ctx context.Context, q Querier, j *AIJob, now time.Time) error {
	res, err := q.ExecContext(ctx, `UPDATE ai_jobs SET status = ?, attempts = ?, corrections = ?, lease_hash = ?, lease_expires_at = ?,
		leased_by = ?, result = ?, produced_by = ?, error = ?, resolution = ?, resolved_by = ?, completed_at = ?, version = version + 1, updated_at = ?
		WHERE id = ? AND version = ?`,
		j.Status, j.Attempts, j.Corrections, nullString(j.LeaseHash), optMS(j.LeaseExpiresAt), j.LeasedBy, optJSON(j.Result), j.ProducedBy, j.Error,
		j.Resolution, nullString(j.ResolvedBy), optMS(j.CompletedAt), ms(now), j.ID, j.Version)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrConflict
	}
	j.Version++
	j.UpdatedAt = now
	return nil
}

// AIJobQuery filters a household's job list.
type AIJobQuery struct {
	Kind    string
	Subject string // prefix match
	Limit   int
}

// ListAIJobs returns a household's jobs, newest first.
func ListAIJobs(ctx context.Context, q Querier, hh string, f AIJobQuery) ([]AIJob, error) {
	query := `SELECT ` + jobCols + ` FROM ai_jobs WHERE household_id = ?`
	args := []any{hh}
	if f.Kind != "" {
		query += ` AND kind = ?`
		args = append(args, f.Kind)
	}
	if f.Subject != "" {
		query += ` AND substr(subject, 1, ?) = ?`
		args = append(args, len(f.Subject), f.Subject)
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AIJob
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// StaleAIJobs returns open jobs past their deadline, and leased jobs
// whose lease expired after the last allowed attempt.
func StaleAIJobs(ctx context.Context, q Querier, now time.Time) ([]AIJob, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+jobCols+` FROM ai_jobs WHERE status IN ('pending', 'leased') AND (deadline_at <= ?
		OR (status = 'leased' AND lease_expires_at <= ? AND attempts >= max_attempts)) ORDER BY created_at`, ms(now), ms(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AIJob
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// NextAIDeadline returns the earliest deadline or lease expiry of an open
// job, for the scheduler; zero if none.
func NextAIDeadline(ctx context.Context, q Querier) (time.Time, error) {
	var v sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT min(CASE WHEN status = 'leased' AND attempts >= max_attempts THEN min(deadline_at, lease_expires_at)
		ELSE deadline_at END) FROM ai_jobs WHERE status IN ('pending', 'leased')`).Scan(&v)
	if err != nil || !v.Valid {
		return time.Time{}, err
	}
	return fromMS(v.Int64), nil
}

// AIUsage is one provider call.
type AIUsage struct {
	HouseholdID    string
	JobID          string
	Provider       string
	Model          string
	PromptVersion  string
	InputTokens    int64
	OutputTokens   int64
	CostMicrocents int64
	Outcome        string
	CreatedAt      time.Time
}

// InsertAIUsage records a provider call.
func InsertAIUsage(ctx context.Context, q Querier, u AIUsage) error {
	_, err := q.ExecContext(ctx, `INSERT INTO ai_usage (household_id, job_id, provider, model, prompt_version, input_tokens, output_tokens,
		cost_microcents, outcome, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.HouseholdID, u.JobID, u.Provider, u.Model, u.PromptVersion, u.InputTokens, u.OutputTokens, u.CostMicrocents, u.Outcome, ms(u.CreatedAt))
	return err
}

// UsageTotals sums provider usage.
type UsageTotals struct {
	Calls          int64
	InputTokens    int64
	OutputTokens   int64
	CostMicrocents int64
}

// AIUsageBetween sums a household's usage in [from, to).
func AIUsageBetween(ctx context.Context, q Querier, hh string, from, to time.Time) (UsageTotals, error) {
	var t UsageTotals
	err := q.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(input_tokens), 0), COALESCE(sum(output_tokens), 0), COALESCE(sum(cost_microcents), 0)
		FROM ai_usage WHERE household_id = ? AND created_at >= ? AND created_at < ?`, hh, ms(from), ms(to)).
		Scan(&t.Calls, &t.InputTokens, &t.OutputTokens, &t.CostMicrocents)
	return t, err
}

// FavoriteTitles returns titles of recipes any member marked as favorite,
// without saying who (aggregated preference context).
func FavoriteTitles(ctx context.Context, q Querier, hh string, limit int) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT r.title FROM recipes r WHERE r.household_id = ? AND r.deleted_at IS NULL
		AND EXISTS (SELECT 1 FROM recipe_favorites f WHERE f.recipe_id = r.id) ORDER BY r.updated_at DESC LIMIT ?`, hh, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// HouseholdLanguage returns the language most members use ("de" if tied
// or unknown).
func HouseholdLanguage(ctx context.Context, q Querier, hh string) (string, error) {
	var lang string
	err := q.QueryRowContext(ctx, `SELECT CASE WHEN sum(u.locale LIKE 'en%') > sum(u.locale NOT LIKE 'en%') THEN 'en' ELSE 'de' END
		FROM memberships m JOIN users u ON u.id = m.user_id WHERE m.household_id = ?`, hh).Scan(&lang)
	if errors.Is(err, sql.ErrNoRows) || lang == "" {
		return "de", nil
	}
	return lang, err
}
