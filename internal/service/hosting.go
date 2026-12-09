// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Quotas limit what one account or household may use. Zero means no
// limit. They protect shared instances; self-hosters keep the defaults.
type Quotas struct {
	HouseholdsPerUser   int
	MembersPerHousehold int
	RecipesPerHousehold int
}

// DefaultQuotas are generous for families and flats.
var DefaultQuotas = Quotas{HouseholdsPerUser: 10, MembersPerHousehold: 20, RecipesPerHousehold: MaxRecipesPerHousehold}

// ErrSignupDisabled: the instance does not allow self-registration.
var ErrSignupDisabled = errors.New("self-registration is disabled")

// QuotaError says which limit was reached.
type QuotaError struct {
	Quota string // households, members, recipes
	Limit int
}

func (e *QuotaError) Error() string {
	return fmt.Sprintf("quota reached: at most %d %s", e.Limit, e.Quota)
}

// ConfigureHosting sets quotas and whether people may sign up themselves.
func (s *Service) ConfigureHosting(signup bool, q Quotas) {
	s.signup, s.quotas = signup, q
}

// SignupEnabled reports whether self-registration is on.
func (s *Service) SignupEnabled() bool { return s.signup }

func (s *Service) checkHouseholdQuota(ctx context.Context, q storage.Querier, userID string) error {
	if s.quotas.HouseholdsPerUser <= 0 {
		return nil
	}
	var n int
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM memberships WHERE user_id = ?`, userID).Scan(&n); err != nil {
		return err
	}
	if n >= s.quotas.HouseholdsPerUser {
		return &QuotaError{Quota: "households", Limit: s.quotas.HouseholdsPerUser}
	}
	return nil
}

func (s *Service) checkMemberQuota(ctx context.Context, q storage.Querier, householdID string) error {
	if s.quotas.MembersPerHousehold <= 0 {
		return nil
	}
	var n int
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM memberships WHERE household_id = ?`, householdID).Scan(&n); err != nil {
		return err
	}
	if n >= s.quotas.MembersPerHousehold {
		return &QuotaError{Quota: "members", Limit: s.quotas.MembersPerHousehold}
	}
	return nil
}

func (s *Service) recipeQuota() int {
	if s.quotas.RecipesPerHousehold > 0 {
		return s.quotas.RecipesPerHousehold
	}
	return MaxRecipesPerHousehold
}

// SignupInput creates an account with its own household.
type SignupInput struct {
	Email, DisplayName, Password, Locale string
	HouseholdName, Timezone, UserAgent   string
}

// Signup creates an account and a household it owns and signs in. Only
// when the operator allows self-registration.
func (s *Service) Signup(ctx context.Context, in SignupInput) (NewSession, error) {
	if !s.signup {
		return NewSession{}, ErrSignupDisabled
	}
	u, _, err := s.createOwner(ctx, CreateOwnerInput{Email: in.Email, DisplayName: in.DisplayName, Password: in.Password, Locale: in.Locale,
		HouseholdName: in.HouseholdName, Timezone: in.Timezone}, "signup")
	if err != nil {
		return NewSession{}, err
	}
	return s.startSession(ctx, u, "password", in.UserAgent)
}

// ---- operator CLI -------------------------------------------------------

// HouseholdInfo is a household as the operator sees it.
type HouseholdInfo struct {
	ID        string
	Name      string
	Members   int
	Recipes   int
	CreatedAt time.Time
}

// OperatorHouseholds lists all households (CLI only).
func (s *Service) OperatorHouseholds(ctx context.Context) ([]HouseholdInfo, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT h.id, h.name, h.created_at,
		(SELECT count(*) FROM memberships m WHERE m.household_id = h.id),
		(SELECT count(*) FROM recipes r WHERE r.household_id = h.id AND r.deleted_at IS NULL)
		FROM households h ORDER BY h.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HouseholdInfo
	for rows.Next() {
		var h HouseholdInfo
		var c int64
		if err := rows.Scan(&h.ID, &h.Name, &c, &h.Members, &h.Recipes); err != nil {
			return nil, err
		}
		h.CreatedAt = time.UnixMilli(c).UTC()
		out = append(out, h)
	}
	return out, rows.Err()
}

// UserInfo is an account as the operator sees it.
type UserInfo struct {
	ID          string
	Email       string
	DisplayName string
	Households  int
	Disabled    bool
	CreatedAt   time.Time
}

// OperatorUsers lists all accounts (CLI only).
func (s *Service) OperatorUsers(ctx context.Context) ([]UserInfo, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT u.id, u.email, u.display_name, u.disabled_at IS NOT NULL, u.created_at,
		(SELECT count(*) FROM memberships m WHERE m.user_id = u.id) FROM users u ORDER BY u.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserInfo
	for rows.Next() {
		var u UserInfo
		var disabled int
		var c int64
		if err := rows.Scan(&u.ID, &u.Email, &u.DisplayName, &disabled, &c, &u.Households); err != nil {
			return nil, err
		}
		u.Disabled, u.CreatedAt = disabled == 1, time.UnixMilli(c).UTC()
		out = append(out, u)
	}
	return out, rows.Err()
}

// OperatorSetDisabled disables or enables an account by e-mail (CLI
// only). Disabling signs the account out everywhere.
func (s *Service) OperatorSetDisabled(ctx context.Context, email string, disabled bool) error {
	email, err := NormalizeEmail(email)
	if err != nil {
		return err
	}
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		u, err := storage.GetUserByEmail(ctx, tx, email)
		if err != nil {
			return err
		}
		var at any
		if disabled {
			at = now.UnixMilli()
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET disabled_at = ?, updated_at = ? WHERE id = ?`, at, now.UnixMilli(), u.ID); err != nil {
			return err
		}
		if disabled {
			if _, err := storage.DeleteUserSessions(ctx, tx, u.ID, ""); err != nil {
				return err
			}
			if _, err := storage.RevokeUserOAuthGrants(ctx, tx, u.ID, now); err != nil {
				return err
			}
		}
		action := "account.enabled"
		if disabled {
			action = "account.disabled"
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{Action: action, TargetType: "user", TargetID: u.ID,
			Details: map[string]any{"via": "cli"}, CreatedAt: now})
	})
}

// OperatorDeleteHousehold deletes a household with all its data (CLI
// only). The name must match as a safeguard.
func (s *Service) OperatorDeleteHousehold(ctx context.Context, id, name string) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		h, err := storage.GetHousehold(ctx, tx, id)
		if err != nil {
			return err
		}
		if strings.TrimSpace(name) != h.Name {
			return invalid("--name", "does not match the household's name")
		}
		if err := storage.DeleteHousehold(ctx, tx, id); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{Action: "household.deleted", TargetType: "household", TargetID: id,
			Details: map[string]any{"name": h.Name, "via": "cli"}, CreatedAt: now})
	})
}

// roleRank orders roles for the last-owner check.
func isOwner(role string) bool { return role == string(household.RoleOwner) }
