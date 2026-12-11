// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Household is a household with its decoded profile.
type Household struct {
	storage.Household
	Profile household.Profile
}

func decodeHousehold(h storage.Household) (Household, error) {
	out := Household{Household: h}
	return out, json.Unmarshal(h.Profile, &out.Profile)
}

func createHousehold(ctx context.Context, tx *sql.Tx, ownerID, name, tz string, now time.Time) (storage.Household, error) {
	h := storage.Household{ID: storage.NewID(), Name: name, Timezone: tz, Profile: mustJSON(household.DefaultProfile()),
		Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := storage.InsertHousehold(ctx, tx, h); err != nil {
		return h, err
	}
	return h, storage.InsertMembership(ctx, tx, storage.Membership{HouseholdID: h.ID, UserID: ownerID,
		Role: string(household.RoleOwner), CreatedAt: now})
}

// membership is the tenant check: a household the user is not a member of
// does not exist for them (404, never 403, so IDs cannot be probed).
func (s *Service) membership(ctx context.Context, q storage.Querier, householdID, userID string, need household.Permission) (storage.Membership, error) {
	m, err := storage.GetMembership(ctx, q, householdID, userID)
	if err != nil {
		return m, err
	}
	if !household.Role(m.Role).Can(need) {
		return m, ErrForbidden
	}
	return m, nil
}

// CreateHousehold creates a household owned by userID.
func (s *Service) CreateHousehold(ctx context.Context, userID, name, tz string) (Household, error) {
	name = strings.TrimSpace(name)
	if err := household.ValidateName(name); err != nil {
		return Household{}, toValidation(err)
	}
	if err := household.ValidateTimezone(tz); err != nil {
		return Household{}, toValidation(err)
	}
	now := s.now()
	var h storage.Household
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.checkHouseholdQuota(ctx, tx, userID); err != nil {
			return err
		}
		var err error
		if h, err = createHousehold(ctx, tx, userID, name, tz, now); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: h.ID, ActorUserID: userID, Action: "household.created",
			TargetType: "household", TargetID: h.ID, CreatedAt: now})
	})
	if err != nil {
		return Household{}, err
	}
	return decodeHousehold(h)
}

// GetHousehold returns a household and the caller's membership.
func (s *Service) GetHousehold(ctx context.Context, userID, householdID string) (Household, storage.Membership, error) {
	m, err := s.membership(ctx, s.db.R, householdID, userID, household.PermRead)
	if err != nil {
		return Household{}, m, err
	}
	h, err := storage.GetHousehold(ctx, s.db.R, householdID)
	if err != nil {
		return Household{}, m, err
	}
	out, err := decodeHousehold(h)
	return out, m, err
}

// HouseholdPatch holds optional changes; Profile replaces the whole profile.
type HouseholdPatch struct {
	Name     *string
	Timezone *string
	Profile  *household.Profile
}

// UpdateHousehold applies patch if expectedVersion matches.
func (s *Service) UpdateHousehold(ctx context.Context, userID, householdID string, expectedVersion int64, patch HouseholdPatch) (Household, error) {
	var out Household
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, userID, household.PermUpdateProfile); err != nil {
			return err
		}
		h, err := storage.GetHousehold(ctx, tx, householdID)
		if err != nil {
			return err
		}
		if h.Version != expectedVersion {
			return ErrVersionMismatch
		}
		cur, err := decodeHousehold(h)
		if err != nil {
			return err
		}
		var changed []string
		if patch.Name != nil {
			name := strings.TrimSpace(*patch.Name)
			if err := household.ValidateName(name); err != nil {
				return toValidation(err)
			}
			h.Name, changed = name, append(changed, "name")
		}
		if patch.Timezone != nil {
			if err := household.ValidateTimezone(*patch.Timezone); err != nil {
				return toValidation(err)
			}
			h.Timezone, changed = *patch.Timezone, append(changed, "timezone")
		}
		pricesChanged := false
		if patch.Profile != nil {
			p := *patch.Profile
			if err := p.Validate(); err != nil {
				return toValidation(err)
			}
			old := cur.Profile
			pricesChanged = old.CurrencyCode() != p.CurrencyCode() || old.PriceCurrent() != p.PriceCurrent() || old.PriceOutdated() != p.PriceOutdated()
			cur.Profile, changed = p, append(changed, "profile")
		}
		h.Profile = mustJSON(cur.Profile)
		v, err := storage.UpdateHousehold(ctx, tx, h, expectedVersion, now)
		if err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return ErrVersionMismatch
			}
			return err
		}
		h.Version, h.UpdatedAt = v, now
		if out, err = decodeHousehold(h); err != nil {
			return err
		}
		if err := storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: userID, Action: "household.updated",
			TargetType: "household", TargetID: householdID, Details: map[string]any{"fields": changed}, CreatedAt: now}); err != nil {
			return err
		}
		if pricesChanged {
			// Costs in the shopping lists depend on currency and price age.
			return s.recomputeUpcoming(ctx, tx, householdID, now)
		}
		return nil
	})
	return out, err
}

// Member is a member as visible to the caller.
type Member struct {
	UserID      string
	DisplayName string
	Email       string // only for owners/admins and oneself
	Role        string
	Allergens   []string // only for oneself
	JoinedAt    time.Time
}

// Members lists the members of a household.
func (s *Service) Members(ctx context.Context, userID, householdID string) ([]Member, error) {
	m, err := s.membership(ctx, s.db.R, householdID, userID, household.PermRead)
	if err != nil {
		return nil, err
	}
	rows, err := storage.ListMembers(ctx, s.db.R, householdID)
	if err != nil {
		return nil, err
	}
	manager := household.Role(m.Role).Can(household.PermManageMembers)
	out := make([]Member, 0, len(rows))
	for _, r := range rows {
		out = append(out, memberView(r, userID, manager))
	}
	return out, nil
}

func memberView(r storage.MemberView, viewerID string, manager bool) Member {
	v := Member{UserID: r.UserID, DisplayName: r.DisplayName, Role: r.Role, JoinedAt: r.CreatedAt}
	if manager || r.UserID == viewerID {
		v.Email = r.Email
	}
	if r.UserID == viewerID {
		v.Allergens = r.Allergens
	}
	return v
}

// MemberPatch holds optional member changes.
type MemberPatch struct {
	Role      *household.Role
	Allergens *[]string
}

// UpdateMember changes a member's role (managers) or allergens (oneself).
func (s *Service) UpdateMember(ctx context.Context, actorID, householdID, targetID string, patch MemberPatch) (Member, error) {
	var out Member
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		actor, err := s.membership(ctx, tx, householdID, actorID, household.PermRead)
		if err != nil {
			return err
		}
		target, err := storage.GetMembership(ctx, tx, householdID, targetID)
		if err != nil {
			return err
		}
		details := map[string]any{}
		if patch.Allergens != nil {
			if actorID != targetID {
				return ErrForbidden // health data is only edited by the person
			}
			list, err := household.ValidateAllergens(*patch.Allergens)
			if err != nil {
				return toValidation(err)
			}
			target.Allergens = list
			details["allergens"] = "changed" // never log the values
		}
		if patch.Role != nil && *patch.Role != household.Role(target.Role) {
			to := *patch.Role
			if !to.Valid() {
				return invalid("/role", "must be owner, admin or member")
			}
			if !household.CanManage(household.Role(actor.Role), household.Role(target.Role), to) {
				return ErrForbidden
			}
			if target.Role == string(household.RoleOwner) {
				if n, err := storage.CountOwners(ctx, tx, householdID); err != nil {
					return err
				} else if n <= 1 {
					return ErrLastOwner
				}
			}
			details["from"], details["to"] = target.Role, string(to)
			target.Role = string(to)
		}
		if err := storage.UpdateMembership(ctx, tx, target); err != nil {
			return err
		}
		if len(details) > 0 {
			if err := storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: actorID, Action: "member.updated",
				TargetType: "user", TargetID: targetID, Details: details, CreatedAt: now}); err != nil {
				return err
			}
		}
		rows, err := storage.ListMembers(ctx, tx, householdID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.UserID == targetID {
				out = memberView(r, actorID, household.Role(actor.Role).Can(household.PermManageMembers))
			}
		}
		return nil
	})
	return out, err
}

// RemoveMember removes targetID; removing oneself means leaving.
func (s *Service) RemoveMember(ctx context.Context, actorID, householdID, targetID string) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		actor, err := s.membership(ctx, tx, householdID, actorID, household.PermRead)
		if err != nil {
			return err
		}
		target, err := storage.GetMembership(ctx, tx, householdID, targetID)
		if err != nil {
			return err
		}
		if actorID != targetID && !household.CanManage(household.Role(actor.Role), household.Role(target.Role), "") {
			return ErrForbidden
		}
		if target.Role == string(household.RoleOwner) {
			if n, err := storage.CountOwners(ctx, tx, householdID); err != nil {
				return err
			} else if n <= 1 {
				return ErrLastOwner
			}
		}
		if err := storage.DeleteMembership(ctx, tx, householdID, targetID); err != nil {
			return err
		}
		action := "member.removed"
		if actorID == targetID {
			action = "member.left"
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: actorID, Action: action,
			TargetType: "user", TargetID: targetID, CreatedAt: now})
	})
}

// AuditPage returns audit events, newest first.
func (s *Service) AuditPage(ctx context.Context, userID, householdID, before string, limit int) ([]storage.AuditEvent, error) {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermReadAudit); err != nil {
		return nil, err
	}
	return storage.ListAudit(ctx, s.db.R, householdID, before, limit)
}

func toValidation(err error) error {
	var v household.ValidationError
	if errors.As(err, &v) {
		out := &ValidationError{}
		for _, f := range v {
			out.Fields = append(out.Fields, FieldError{Field: f.Field, Message: f.Message})
		}
		return out
	}
	return err
}
