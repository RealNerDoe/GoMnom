// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"time"
)

// Invitation is a one-time link into a household.
type Invitation struct {
	ID            string
	HouseholdID   string
	TokenHash     string
	Role          string
	Label         string
	CreatedBy     string
	CreatedByName string // joined for display
	CreatedAt     time.Time
	ExpiresAt     time.Time
	AcceptedAt    *time.Time
	RevokedAt     *time.Time
}

// Usable reports whether the invitation can still be accepted at now.
func (i Invitation) Usable(now time.Time) bool {
	return i.AcceptedAt == nil && i.RevokedAt == nil && now.Before(i.ExpiresAt)
}

const invitationCols = `i.id, i.household_id, i.token_hash, i.role, i.label, i.created_by, coalesce(u.display_name, ''),
	i.created_at, i.expires_at, i.accepted_at, i.revoked_at`

func scanInvitation(row interface{ Scan(...any) error }) (Invitation, error) {
	var inv Invitation
	var c, e int64
	var acc, rev sql.NullInt64
	if err := row.Scan(&inv.ID, &inv.HouseholdID, &inv.TokenHash, &inv.Role, &inv.Label, &inv.CreatedBy, &inv.CreatedByName,
		&c, &e, &acc, &rev); err != nil {
		return inv, notFound(err)
	}
	inv.CreatedAt, inv.ExpiresAt = fromMS(c), fromMS(e)
	if acc.Valid {
		t := fromMS(acc.Int64)
		inv.AcceptedAt = &t
	}
	if rev.Valid {
		t := fromMS(rev.Int64)
		inv.RevokedAt = &t
	}
	return inv, nil
}

// InsertInvitation stores a new invitation.
func InsertInvitation(ctx context.Context, q Querier, inv Invitation) error {
	_, err := q.ExecContext(ctx, `INSERT INTO invitations (id, household_id, token_hash, role, label, created_by, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, inv.ID, inv.HouseholdID, inv.TokenHash, inv.Role, inv.Label, inv.CreatedBy, ms(inv.CreatedAt), ms(inv.ExpiresAt))
	return err
}

// GetInvitationByTokenHash loads an invitation regardless of its state.
func GetInvitationByTokenHash(ctx context.Context, q Querier, tokenHash string) (Invitation, error) {
	return scanInvitation(q.QueryRowContext(ctx, `SELECT `+invitationCols+` FROM invitations i
		LEFT JOIN users u ON u.id = i.created_by WHERE i.token_hash = ?`, tokenHash))
}

// ListOpenInvitations returns invitations of a household that can still be used.
func ListOpenInvitations(ctx context.Context, q Querier, householdID string, now time.Time) ([]Invitation, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+invitationCols+` FROM invitations i LEFT JOIN users u ON u.id = i.created_by
		WHERE i.household_id = ? AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > ?
		ORDER BY i.created_at DESC`, householdID, ms(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invitation{}
	for rows.Next() {
		inv, err := scanInvitation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// MarkInvitationAccepted consumes an invitation exactly once.
func MarkInvitationAccepted(ctx context.Context, q Querier, id, userID string, now time.Time) error {
	r, err := q.ExecContext(ctx, `UPDATE invitations SET accepted_at = ?, accepted_by = ?
		WHERE id = ? AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > ?`, ms(now), userID, id, ms(now))
	return affected(r, err)
}

// RevokeInvitation invalidates an open invitation of a household.
func RevokeInvitation(ctx context.Context, q Querier, householdID, id string, now time.Time) error {
	r, err := q.ExecContext(ctx, `UPDATE invitations SET revoked_at = ?
		WHERE id = ? AND household_id = ? AND accepted_at IS NULL AND revoked_at IS NULL`, ms(now), id, householdID)
	return affected(r, err)
}
