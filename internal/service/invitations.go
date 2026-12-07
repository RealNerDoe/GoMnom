// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Invitation errors.
var (
	ErrInvitationInvalid = errors.New("invitation is unknown, used, revoked or expired")
	ErrAlreadyMember     = errors.New("already a member of this household")
)

// Invitation limits.
const (
	DefaultInvitationDays = 7
	MaxInvitationDays     = 30
)

// CanInvite reports whether actor may invite someone with role to: owners
// invite any role, admins only plain members.
func CanInvite(actor, to household.Role) bool {
	if !actor.Can(household.PermManageMembers) || !to.Valid() {
		return false
	}
	return actor == household.RoleOwner || to == household.RoleMember
}

// CreateInvitation creates a one-time invitation and returns its token,
// which is shown once and never stored.
// MaxOpenInvitations caps invitations that are neither used nor expired.
const MaxOpenInvitations = 30

func (s *Service) CreateInvitation(ctx context.Context, actorID, householdID string, role household.Role, label string, days int) (storage.Invitation, string, error) {
	var inv storage.Invitation
	token := auth.NewToken("")
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		// Tenant check first: foreign households answer 404, never 422.
		m, err := s.membership(ctx, tx, householdID, actorID, household.PermManageMembers)
		if err != nil {
			return err
		}
		label = strings.TrimSpace(label)
		if utf8.RuneCountInString(label) > 40 {
			return invalid("/label", "must be at most 40 characters")
		}
		if days == 0 {
			days = DefaultInvitationDays
		}
		if days < 1 || days > MaxInvitationDays {
			return invalid("/expiresInDays", "must be between 1 and 30")
		}
		if !role.Valid() {
			return invalid("/role", "must be owner, admin or member")
		}
		if !CanInvite(household.Role(m.Role), role) {
			return ErrForbidden
		}
		var open int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM invitations WHERE household_id = ? AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > ?`,
			householdID, now.UnixMilli()).Scan(&open); err != nil {
			return err
		}
		if open >= MaxOpenInvitations {
			return &QuotaError{Quota: "open invitations", Limit: MaxOpenInvitations}
		}
		inv = storage.Invitation{ID: storage.NewID(), HouseholdID: householdID, TokenHash: auth.HashToken(token), Role: string(role),
			Label: label, CreatedBy: actorID, CreatedAt: now, ExpiresAt: now.Add(time.Duration(days) * 24 * time.Hour)}
		if err := storage.InsertInvitation(ctx, tx, inv); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: actorID, Action: "invitation.created",
			TargetType: "invitation", TargetID: inv.ID, Details: map[string]any{"role": string(role), "days": days}, CreatedAt: now})
	})
	return inv, token, err
}

// Invitations lists open invitations of a household (managers only).
func (s *Service) Invitations(ctx context.Context, actorID, householdID string) ([]storage.Invitation, error) {
	if _, err := s.membership(ctx, s.db.R, householdID, actorID, household.PermManageMembers); err != nil {
		return nil, err
	}
	return storage.ListOpenInvitations(ctx, s.db.R, householdID, s.now())
}

// RevokeInvitation invalidates an open invitation.
func (s *Service) RevokeInvitation(ctx context.Context, actorID, householdID, id string) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, actorID, household.PermManageMembers); err != nil {
			return err
		}
		if err := storage.RevokeInvitation(ctx, tx, householdID, id, now); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: actorID, Action: "invitation.revoked",
			TargetType: "invitation", TargetID: id, CreatedAt: now})
	})
}

// InvitationPreview is what an invitee sees before accepting.
type InvitationPreview struct {
	HouseholdName string
	Role          string
	InvitedBy     string
	ExpiresAt     time.Time
}

func (s *Service) usableInvitation(ctx context.Context, q storage.Querier, token string) (storage.Invitation, error) {
	if token == "" || len(token) > 128 {
		return storage.Invitation{}, ErrInvitationInvalid
	}
	inv, err := storage.GetInvitationByTokenHash(ctx, q, auth.HashToken(token))
	if errors.Is(err, storage.ErrNotFound) || (err == nil && !inv.Usable(s.now())) {
		return inv, ErrInvitationInvalid
	}
	return inv, err
}

// PreviewInvitation shows the household behind a valid token.
func (s *Service) PreviewInvitation(ctx context.Context, token string) (InvitationPreview, error) {
	inv, err := s.usableInvitation(ctx, s.db.R, token)
	if err != nil {
		return InvitationPreview{}, err
	}
	h, err := storage.GetHousehold(ctx, s.db.R, inv.HouseholdID)
	if err != nil {
		return InvitationPreview{}, err
	}
	return InvitationPreview{HouseholdName: h.Name, Role: inv.Role, InvitedBy: inv.CreatedByName, ExpiresAt: inv.ExpiresAt}, nil
}

// join adds userID with the invitation's role and consumes the invitation.
func (s *Service) join(ctx context.Context, tx *sql.Tx, inv storage.Invitation, userID string, now time.Time) error {
	if _, err := storage.GetMembership(ctx, tx, inv.HouseholdID, userID); err == nil {
		return ErrAlreadyMember
	} else if !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	if err := s.checkMemberQuota(ctx, tx, inv.HouseholdID); err != nil {
		return err
	}
	if err := s.checkHouseholdQuota(ctx, tx, userID); err != nil {
		return err
	}
	if err := storage.MarkInvitationAccepted(ctx, tx, inv.ID, userID, now); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return ErrInvitationInvalid // used concurrently
		}
		return err
	}
	if err := storage.InsertMembership(ctx, tx, storage.Membership{HouseholdID: inv.HouseholdID, UserID: userID, Role: inv.Role, CreatedAt: now}); err != nil {
		return err
	}
	return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: inv.HouseholdID, ActorUserID: userID, Action: "member.joined",
		TargetType: "user", TargetID: userID, Details: map[string]any{"invitation": inv.ID, "role": inv.Role}, CreatedAt: now})
}

// AcceptInvitation adds a signed-in user to the invitation's household.
func (s *Service) AcceptInvitation(ctx context.Context, userID, token string) (string, error) {
	now := s.now()
	var householdID string
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		inv, err := s.usableInvitation(ctx, tx, token)
		if err != nil {
			return err
		}
		householdID = inv.HouseholdID
		return s.join(ctx, tx, inv, userID, now)
	})
	return householdID, err
}

// RegisterInput creates an account through an invitation.
type RegisterInput struct {
	Token, Email, DisplayName, Password, Locale, UserAgent string
}

// RegisterWithInvitation creates an account, joins the household and signs
// in. Accounts can only be created this way or through the CLI.
func (s *Service) RegisterWithInvitation(ctx context.Context, in RegisterInput) (NewSession, error) {
	email, err := NormalizeEmail(in.Email)
	if err != nil {
		return NewSession{}, err
	}
	name, err := validDisplayName(in.DisplayName)
	if err != nil {
		return NewSession{}, err
	}
	if in.Locale == "" {
		in.Locale = "en"
	}
	if err := validLocale(in.Locale); err != nil {
		return NewSession{}, err
	}
	if err := policy(in.Password, "/password"); err != nil {
		return NewSession{}, err
	}
	// Check the token before the expensive hash.
	if _, err := s.usableInvitation(ctx, s.db.R, in.Token); err != nil {
		return NewSession{}, err
	}
	hash, err := s.hasher.Hash(ctx, in.Password)
	if err != nil {
		return NewSession{}, err
	}
	now := s.now()
	u := storage.User{ID: storage.NewID(), Email: email, DisplayName: name, Locale: in.Locale, CreatedAt: now, UpdatedAt: now}
	err = s.db.WithTx(ctx, func(tx *sql.Tx) error {
		inv, err := s.usableInvitation(ctx, tx, in.Token)
		if err != nil {
			return err
		}
		if err := storage.InsertUser(ctx, tx, u); err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return ErrEmailTaken
			}
			return err
		}
		if err := storage.SetPasswordHash(ctx, tx, u.ID, hash, now); err != nil {
			return err
		}
		return s.join(ctx, tx, inv, u.ID, now)
	})
	if err != nil {
		return NewSession{}, err
	}
	return s.startSession(ctx, u, "password", in.UserAgent)
}

// TransferOwnership makes targetID an owner and the acting owner an admin.
func (s *Service) TransferOwnership(ctx context.Context, sess storage.Session, householdID, targetID string) error {
	if err := s.RequireRecentAuth(sess); err != nil {
		return err
	}
	if targetID == sess.UserID {
		return invalid("/userId", "choose another member")
	}
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		actor, err := s.membership(ctx, tx, householdID, sess.UserID, household.PermTransfer)
		if err != nil {
			return err
		}
		target, err := storage.GetMembership(ctx, tx, householdID, targetID)
		if err != nil {
			return err
		}
		target.Role = string(household.RoleOwner)
		actor.Role = string(household.RoleAdmin)
		if err := storage.UpdateMembership(ctx, tx, target); err != nil {
			return err
		}
		if err := storage.UpdateMembership(ctx, tx, actor); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: sess.UserID, Action: "household.ownership_transferred",
			TargetType: "user", TargetID: targetID, CreatedAt: now})
	})
}

// DeleteHousehold removes a household with all its data (owners only).
func (s *Service) DeleteHousehold(ctx context.Context, sess storage.Session, householdID string) error {
	if err := s.RequireRecentAuth(sess); err != nil {
		return err
	}
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, sess.UserID, household.PermDelete); err != nil {
			return err
		}
		h, err := storage.GetHousehold(ctx, tx, householdID)
		if err != nil {
			return err
		}
		if err := storage.DeleteHousehold(ctx, tx, householdID); err != nil {
			return err
		}
		// Account-level entry: the household's own log is deleted with it.
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{ActorUserID: sess.UserID, Action: "household.deleted",
			TargetType: "household", TargetID: householdID, Details: map[string]any{"name": h.Name}, CreatedAt: now})
	})
}
