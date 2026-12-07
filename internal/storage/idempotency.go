// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// IdempotencyRecord is a stored request/response pair.
type IdempotencyRecord struct {
	Scope, Key   string
	Method, Path string
	RequestHash  string
	StatusCode   int // 0 while the request is in progress
	Headers      map[string]string
	ResponseBody []byte
	CreatedAt    time.Time
	ExpiresAt    time.Time
}

// InProgress reports whether the original request has not finished yet.
func (r IdempotencyRecord) InProgress() bool { return r.StatusCode == 0 }

// IdempotencyStore persists Idempotency-Key state.
type IdempotencyStore struct {
	db  *DB
	now func() time.Time
}

// NewIdempotencyStore creates the store. now may be nil.
func NewIdempotencyStore(db *DB, now func() time.Time) *IdempotencyStore {
	if now == nil {
		now = time.Now
	}
	return &IdempotencyStore{db: db, now: now}
}

// Reserve claims (scope, key) for a new request. It returns (nil, true, nil)
// when the caller owns the key now, or the existing record otherwise.
// Expired records and in-progress records older than staleAfter are replaced.
func (s *IdempotencyStore) Reserve(ctx context.Context, rec IdempotencyRecord, ttl, staleAfter time.Duration) (*IdempotencyRecord, bool, error) {
	now := s.now()
	var existing *IdempotencyRecord
	reserved := false
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		cur, err := getIdempotency(ctx, tx, rec.Scope, rec.Key)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			expired := !now.Before(cur.ExpiresAt)
			stale := cur.InProgress() && now.Sub(cur.CreatedAt) > staleAfter
			if !expired && !stale {
				existing = &cur
				return nil
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM idempotency_keys WHERE scope = ? AND key = ?`, rec.Scope, rec.Key); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO idempotency_keys
			(scope, key, method, path, request_hash, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			rec.Scope, rec.Key, rec.Method, rec.Path, rec.RequestHash, now.UnixMilli(), now.Add(ttl).UnixMilli())
		reserved = err == nil
		return err
	})
	return existing, reserved, err
}

// Complete stores the final response of a reserved key.
func (s *IdempotencyStore) Complete(ctx context.Context, scope, key string, status int, headers map[string]string, body []byte) error {
	h, err := json.Marshal(headers)
	if err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `UPDATE idempotency_keys
		SET status_code = ?, response_headers = ?, response_body = ?
		WHERE scope = ? AND key = ? AND status_code IS NULL`,
		status, string(h), body, scope, key)
	return err
}

// Release drops a reservation so the client may retry (e.g. after a 5xx).
func (s *IdempotencyStore) Release(ctx context.Context, scope, key string) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM idempotency_keys WHERE scope = ? AND key = ? AND status_code IS NULL`, scope, key)
	return err
}

// PurgeExpired deletes expired records and returns how many were removed.
func (s *IdempotencyStore) PurgeExpired(ctx context.Context) (int64, error) {
	r, err := s.db.W.ExecContext(ctx, `DELETE FROM idempotency_keys WHERE expires_at <= ?`, s.now().UnixMilli())
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

func getIdempotency(ctx context.Context, tx *sql.Tx, scope, key string) (IdempotencyRecord, error) {
	var r IdempotencyRecord
	var status sql.NullInt64
	var headers sql.NullString
	var created, expires int64
	err := tx.QueryRowContext(ctx, `SELECT scope, key, method, path, request_hash, status_code, response_headers, response_body, created_at, expires_at
		FROM idempotency_keys WHERE scope = ? AND key = ?`, scope, key).
		Scan(&r.Scope, &r.Key, &r.Method, &r.Path, &r.RequestHash, &status, &headers, &r.ResponseBody, &created, &expires)
	if err != nil {
		return r, err
	}
	r.StatusCode = int(status.Int64)
	if headers.Valid && headers.String != "" {
		if err := json.Unmarshal([]byte(headers.String), &r.Headers); err != nil {
			return r, err
		}
	}
	r.CreatedAt = time.UnixMilli(created)
	r.ExpiresAt = time.UnixMilli(expires)
	return r, nil
}
