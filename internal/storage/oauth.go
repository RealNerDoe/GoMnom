// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// OAuthClient is an MCP client known to the authorization server.
type OAuthClient struct {
	ID           string
	Name         string
	ClientURI    string
	RedirectURIs []string
	Kind         string // "registered" or "metadata"
	CreatedAt    time.Time
	FetchedAt    *time.Time
	LastUsedAt   *time.Time
}

// OAuthRequest is a pending authorization request.
type OAuthRequest struct {
	IDHash        string
	ClientID      string
	RedirectURI   string
	State         string
	Scopes        []string
	CodeChallenge string
	Resource      string
	CreatedAt     time.Time
	ExpiresAt     time.Time
}

// OAuthGrant is a person's consent for a client in a household.
type OAuthGrant struct {
	ID          string
	ClientID    string
	ClientName  string
	ClientURI   string
	UserID      string
	UserName    string
	HouseholdID string
	Scopes      []string
	Resource    string
	CreatedAt   time.Time
	LastUsedAt  *time.Time
	RevokedAt   *time.Time
}

// OAuthToken is a code, access or refresh token of a grant.
type OAuthToken struct {
	ID            string
	GrantID       string
	Kind          string
	RedirectURI   string
	CodeChallenge string
	CreatedAt     time.Time
	ExpiresAt     time.Time
	UsedAt        *time.Time
	RevokedAt     *time.Time
}

// UpsertOAuthClient inserts a client or refreshes a metadata client.
func UpsertOAuthClient(ctx context.Context, q Querier, c OAuthClient) error {
	uris, err := json.Marshal(nonNil(c.RedirectURIs))
	if err != nil {
		return err
	}
	var fetched any
	if c.FetchedAt != nil {
		fetched = ms(*c.FetchedAt)
	}
	_, err = q.ExecContext(ctx, `INSERT INTO oauth_clients (id, name, client_uri, redirect_uris, kind, created_at, fetched_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, client_uri = excluded.client_uri,
			redirect_uris = excluded.redirect_uris, fetched_at = excluded.fetched_at`,
		c.ID, c.Name, c.ClientURI, string(uris), c.Kind, ms(c.CreatedAt), fetched)
	return err
}

// GetOAuthClient loads a client.
func GetOAuthClient(ctx context.Context, q Querier, id string) (OAuthClient, error) {
	var c OAuthClient
	var uris string
	var created int64
	var fetched, used sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT id, name, client_uri, redirect_uris, kind, created_at, fetched_at, last_used_at
		FROM oauth_clients WHERE id = ?`, id).Scan(&c.ID, &c.Name, &c.ClientURI, &uris, &c.Kind, &created, &fetched, &used)
	if err != nil {
		return c, notFound(err)
	}
	c.CreatedAt, c.FetchedAt, c.LastUsedAt = fromMS(created), optTime(fetched), optTime(used)
	return c, json.Unmarshal([]byte(uris), &c.RedirectURIs)
}

// CountOAuthClients counts registered clients (for the registration cap).
func CountOAuthClients(ctx context.Context, q Querier) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM oauth_clients`).Scan(&n)
	return n, err
}

// TouchOAuthClient records the use of a client.
func TouchOAuthClient(ctx context.Context, q Querier, id string, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE oauth_clients SET last_used_at = ? WHERE id = ?`, ms(now), id)
	return err
}

// InsertOAuthRequest stores a pending authorization request.
func InsertOAuthRequest(ctx context.Context, q Querier, r OAuthRequest) error {
	scopes, err := json.Marshal(nonNil(r.Scopes))
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `INSERT INTO oauth_requests (id_hash, client_id, redirect_uri, state, scopes, code_challenge, resource, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, r.IDHash, r.ClientID, r.RedirectURI, r.State, string(scopes), r.CodeChallenge, r.Resource,
		ms(r.CreatedAt), ms(r.ExpiresAt))
	return err
}

// GetOAuthRequest loads an unexpired request.
func GetOAuthRequest(ctx context.Context, q Querier, idHash string, now time.Time) (OAuthRequest, error) {
	var r OAuthRequest
	var scopes string
	var c, e int64
	err := q.QueryRowContext(ctx, `SELECT id_hash, client_id, redirect_uri, state, scopes, code_challenge, resource, created_at, expires_at
		FROM oauth_requests WHERE id_hash = ? AND expires_at > ?`, idHash, ms(now)).
		Scan(&r.IDHash, &r.ClientID, &r.RedirectURI, &r.State, &scopes, &r.CodeChallenge, &r.Resource, &c, &e)
	if err != nil {
		return r, notFound(err)
	}
	r.CreatedAt, r.ExpiresAt = fromMS(c), fromMS(e)
	return r, json.Unmarshal([]byte(scopes), &r.Scopes)
}

// DeleteOAuthRequest removes a request once it is decided.
func DeleteOAuthRequest(ctx context.Context, q Querier, idHash string) error {
	r, err := q.ExecContext(ctx, `DELETE FROM oauth_requests WHERE id_hash = ?`, idHash)
	return affected(r, err)
}

// InsertOAuthGrant stores a grant.
func InsertOAuthGrant(ctx context.Context, q Querier, g OAuthGrant) error {
	scopes, err := json.Marshal(nonNil(g.Scopes))
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `INSERT INTO oauth_grants (id, client_id, user_id, household_id, scopes, resource, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, g.ID, g.ClientID, g.UserID, g.HouseholdID, string(scopes), g.Resource, ms(g.CreatedAt))
	return err
}

const grantSelect = `SELECT g.id, g.client_id, c.name, c.client_uri, g.user_id, u.display_name, g.household_id, g.scopes, g.resource,
	g.created_at, g.last_used_at, g.revoked_at
	FROM oauth_grants g JOIN oauth_clients c ON c.id = g.client_id JOIN users u ON u.id = g.user_id`

func scanGrant(row interface{ Scan(...any) error }) (OAuthGrant, error) {
	var g OAuthGrant
	var scopes string
	var created int64
	var used, revoked sql.NullInt64
	if err := row.Scan(&g.ID, &g.ClientID, &g.ClientName, &g.ClientURI, &g.UserID, &g.UserName, &g.HouseholdID, &scopes, &g.Resource,
		&created, &used, &revoked); err != nil {
		return g, notFound(err)
	}
	g.CreatedAt, g.LastUsedAt, g.RevokedAt = fromMS(created), optTime(used), optTime(revoked)
	return g, json.Unmarshal([]byte(scopes), &g.Scopes)
}

// GetOAuthGrant loads a grant, revoked or not.
func GetOAuthGrant(ctx context.Context, q Querier, id string) (OAuthGrant, error) {
	return scanGrant(q.QueryRowContext(ctx, grantSelect+` WHERE g.id = ?`, id))
}

func listGrants(ctx context.Context, q Querier, where string, arg string) ([]OAuthGrant, error) {
	rows, err := q.QueryContext(ctx, grantSelect+` WHERE `+where+` AND g.revoked_at IS NULL ORDER BY g.created_at DESC, g.id`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OAuthGrant{}
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ListUserGrants returns a person's active grants.
func ListUserGrants(ctx context.Context, q Querier, userID string) ([]OAuthGrant, error) {
	return listGrants(ctx, q, `g.user_id = ?`, userID)
}

// ListHouseholdGrants returns the active grants of a household.
func ListHouseholdGrants(ctx context.Context, q Querier, householdID string) ([]OAuthGrant, error) {
	return listGrants(ctx, q, `g.household_id = ?`, householdID)
}

// RevokeOAuthGrant revokes a grant and all its tokens.
func RevokeOAuthGrant(ctx context.Context, q Querier, id string, now time.Time) error {
	if _, err := q.ExecContext(ctx, `UPDATE oauth_grants SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, ms(now), id); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `UPDATE oauth_tokens SET revoked_at = ? WHERE grant_id = ? AND revoked_at IS NULL`, ms(now), id)
	return err
}

// RevokeUserOAuthGrants revokes every AI app connection of a person with
// their tokens and returns how many grants were active.
func RevokeUserOAuthGrants(ctx context.Context, q Querier, userID string, now time.Time) (int64, error) {
	if _, err := q.ExecContext(ctx, `UPDATE oauth_tokens SET revoked_at = ? WHERE revoked_at IS NULL
		AND grant_id IN (SELECT id FROM oauth_grants WHERE user_id = ?)`, ms(now), userID); err != nil {
		return 0, err
	}
	r, err := q.ExecContext(ctx, `UPDATE oauth_grants SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`, ms(now), userID)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// TouchOAuthGrant records the use time of a grant.
func TouchOAuthGrant(ctx context.Context, q Querier, id string, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE oauth_grants SET last_used_at = ? WHERE id = ?`, ms(now), id)
	return err
}

// InsertOAuthToken stores a code or token hash.
func InsertOAuthToken(ctx context.Context, q Querier, t OAuthToken, hash string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO oauth_tokens (id, grant_id, kind, token_hash, redirect_uri, code_challenge, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, t.ID, t.GrantID, t.Kind, hash, t.RedirectURI, t.CodeChallenge, ms(t.CreatedAt), ms(t.ExpiresAt))
	return err
}

// GetOAuthTokenByHash loads a code or token of the given kind, including
// used, revoked and expired ones (the caller decides).
func GetOAuthTokenByHash(ctx context.Context, q Querier, kind, hash string) (OAuthToken, error) {
	var t OAuthToken
	var c, e int64
	var used, revoked sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT id, grant_id, kind, redirect_uri, code_challenge, created_at, expires_at, used_at, revoked_at
		FROM oauth_tokens WHERE token_hash = ? AND kind = ?`, hash, kind).
		Scan(&t.ID, &t.GrantID, &t.Kind, &t.RedirectURI, &t.CodeChallenge, &c, &e, &used, &revoked)
	if err != nil {
		return t, notFound(err)
	}
	t.CreatedAt, t.ExpiresAt, t.UsedAt, t.RevokedAt = fromMS(c), fromMS(e), optTime(used), optTime(revoked)
	return t, nil
}

// UseOAuthToken marks a single-use code or refresh token as used. It
// reports false when it was already used (a replay).
func UseOAuthToken(ctx context.Context, q Querier, id string, now time.Time) (bool, error) {
	r, err := q.ExecContext(ctx, `UPDATE oauth_tokens SET used_at = ? WHERE id = ? AND used_at IS NULL`, ms(now), id)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n == 1, err
}

// RevokeOAuthTokenByID revokes one token.
func RevokeOAuthTokenByID(ctx context.Context, q Querier, id string, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE oauth_tokens SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, ms(now), id)
	return err
}

// SweepOAuth removes expired requests and tokens, revoked grants after
// retention, and clients that never got a grant within the grace period.
func SweepOAuth(ctx context.Context, q Querier, now time.Time, retention, clientGrace time.Duration) error {
	stmts := []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM oauth_requests WHERE expires_at <= ?`, []any{ms(now)}},
		{`DELETE FROM oauth_tokens WHERE expires_at <= ?`, []any{ms(now.Add(-retention))}},
		{`DELETE FROM oauth_grants WHERE revoked_at IS NOT NULL AND revoked_at <= ?`, []any{ms(now.Add(-retention))}},
		{`DELETE FROM oauth_clients WHERE coalesce(last_used_at, created_at) <= ?
			AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client_id = oauth_clients.id)`, []any{ms(now.Add(-clientGrace))}},
	}
	for _, s := range stmts {
		if _, err := q.ExecContext(ctx, s.sql, s.args...); err != nil {
			return err
		}
	}
	return nil
}
