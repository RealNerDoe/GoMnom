// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// ServiceAccount is a household-bound non-human principal.
type ServiceAccount struct {
	ID          string
	HouseholdID string
	Name        string
	Scopes      []string
	CreatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	// Current token (the newest unrevoked one), if any.
	TokenHint  string
	ExpiresAt  *time.Time
	LastUsedAt *time.Time
}

// ServiceToken is a resolved, valid bearer token.
type ServiceToken struct {
	ID         string
	Account    ServiceAccount
	ExpiresAt  time.Time
	LastUsedAt *time.Time
	// OnBehalfOf is set for OAuth access tokens (ADR 0013): the token acts
	// for this person, never beyond their role. Account then describes the
	// grant (ID), the client (Name) and the consented scopes.
	OnBehalfOf string
}

func optTime(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := fromMS(v.Int64)
	return &t
}

// InsertServiceAccount stores an account.
func InsertServiceAccount(ctx context.Context, q Querier, a ServiceAccount) error {
	scopes, err := json.Marshal(nonNil(a.Scopes))
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `INSERT INTO service_accounts (id, household_id, name, scopes, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, a.ID, a.HouseholdID, a.Name, string(scopes), a.CreatedBy, ms(a.CreatedAt), ms(a.UpdatedAt))
	return err
}

// UpdateServiceAccount changes name and scopes of a household's account.
func UpdateServiceAccount(ctx context.Context, q Querier, a ServiceAccount) error {
	scopes, err := json.Marshal(nonNil(a.Scopes))
	if err != nil {
		return err
	}
	r, err := q.ExecContext(ctx, `UPDATE service_accounts SET name = ?, scopes = ?, updated_at = ? WHERE id = ? AND household_id = ?`,
		a.Name, string(scopes), ms(a.UpdatedAt), a.ID, a.HouseholdID)
	return affected(r, err)
}

// DeleteServiceAccount removes an account and its tokens.
func DeleteServiceAccount(ctx context.Context, q Querier, householdID, id string) error {
	r, err := q.ExecContext(ctx, `DELETE FROM service_accounts WHERE id = ? AND household_id = ?`, id, householdID)
	return affected(r, err)
}

const serviceAccountSelect = `SELECT a.id, a.household_id, a.name, a.scopes, a.created_by, a.created_at, a.updated_at,
	coalesce(t.token_hint, ''), t.expires_at, t.last_used_at
	FROM service_accounts a
	LEFT JOIN service_tokens t ON t.id = (
		SELECT id FROM service_tokens WHERE service_account_id = a.id AND revoked_at IS NULL ORDER BY created_at DESC LIMIT 1)`

func scanServiceAccount(row interface{ Scan(...any) error }) (ServiceAccount, error) {
	var a ServiceAccount
	var scopes string
	var c, u int64
	var exp, used sql.NullInt64
	if err := row.Scan(&a.ID, &a.HouseholdID, &a.Name, &scopes, &a.CreatedBy, &c, &u, &a.TokenHint, &exp, &used); err != nil {
		return a, notFound(err)
	}
	a.CreatedAt, a.UpdatedAt, a.ExpiresAt, a.LastUsedAt = fromMS(c), fromMS(u), optTime(exp), optTime(used)
	return a, json.Unmarshal([]byte(scopes), &a.Scopes)
}

// GetServiceAccount loads an account of a household.
func GetServiceAccount(ctx context.Context, q Querier, householdID, id string) (ServiceAccount, error) {
	return scanServiceAccount(q.QueryRowContext(ctx, serviceAccountSelect+` WHERE a.id = ? AND a.household_id = ?`, id, householdID))
}

// ListServiceAccounts returns the accounts of a household by name.
func ListServiceAccounts(ctx context.Context, q Querier, householdID string) ([]ServiceAccount, error) {
	rows, err := q.QueryContext(ctx, serviceAccountSelect+` WHERE a.household_id = ? ORDER BY a.name, a.id`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ServiceAccount{}
	for rows.Next() {
		a, err := scanServiceAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// RevokeServiceTokens revokes all active tokens of an account.
func RevokeServiceTokens(ctx context.Context, q Querier, accountID string, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE service_tokens SET revoked_at = ? WHERE service_account_id = ? AND revoked_at IS NULL`, ms(now), accountID)
	return err
}

// InsertServiceToken stores a token hash.
func InsertServiceToken(ctx context.Context, q Querier, id, accountID, hash, hint string, now, expires time.Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO service_tokens (id, service_account_id, token_hash, token_hint, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)`, id, accountID, hash, hint, ms(now), ms(expires))
	return err
}

// GetServiceTokenByHash resolves a valid (unrevoked, unexpired) token.
func GetServiceTokenByHash(ctx context.Context, q Querier, hash string, now time.Time) (ServiceToken, error) {
	var t ServiceToken
	var exp int64
	var used sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT id, service_account_id, expires_at, last_used_at FROM service_tokens
		WHERE token_hash = ? AND revoked_at IS NULL AND expires_at > ?`, hash, ms(now)).Scan(&t.ID, &t.Account.ID, &exp, &used)
	if err != nil {
		return t, notFound(err)
	}
	t.ExpiresAt, t.LastUsedAt = fromMS(exp), optTime(used)
	var scopes string
	var c, u int64
	err = q.QueryRowContext(ctx, `SELECT household_id, name, scopes, created_by, created_at, updated_at FROM service_accounts WHERE id = ?`, t.Account.ID).
		Scan(&t.Account.HouseholdID, &t.Account.Name, &scopes, &t.Account.CreatedBy, &c, &u)
	if err != nil {
		return t, notFound(err)
	}
	t.Account.CreatedAt, t.Account.UpdatedAt = fromMS(c), fromMS(u)
	return t, json.Unmarshal([]byte(scopes), &t.Account.Scopes)
}

// TouchServiceToken records the use time.
func TouchServiceToken(ctx context.Context, q Querier, id string, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE service_tokens SET last_used_at = ? WHERE id = ?`, ms(now), id)
	return err
}
