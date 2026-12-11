// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Scopes a service account can be granted. Each endpoint that accepts
// bearer tokens names exactly one of them; endpoints for later phases
// (recipes, agent jobs, calendar) reuse these names.
const (
	ScopeHouseholdRead = "household:read" // household profile
	ScopeRecipesRead   = "recipes:read"
	ScopeRecipesWrite  = "recipes:write"
	ScopeJobsClaim     = "jobs:claim"    // agent: take generation jobs
	ScopeJobsComplete  = "jobs:complete" // agent: deliver results
	ScopeCalendarRead  = "calendar:read"
	ScopeShoppingRead  = "shopping:read"  // shopping list, e.g. for a smart display
	ScopeShoppingWrite = "shopping:write" // where to buy items of a week's list (ADR 0019)
	// Catalog maintenance (ADR 0018); reading stays with recipes:read.
	ScopeNutritionWrite = "nutrition:write" // the household's nutrition values
	ScopePricesWrite    = "prices:write"    // real price observations, e.g. from a receipt
	ScopePricesEstimate = "prices:estimate" // reference prices, never the price history
)

// Scopes lists all scopes in display order.
var Scopes = []string{ScopeHouseholdRead, ScopeRecipesRead, ScopeRecipesWrite, ScopeNutritionWrite, ScopePricesWrite, ScopePricesEstimate,
	ScopeJobsClaim, ScopeJobsComplete, ScopeCalendarRead, ScopeShoppingRead, ScopeShoppingWrite}

// Service account errors.
var (
	ErrInvalidToken      = errors.New("invalid or expired token")
	ErrInsufficientScope = errors.New("token lacks the required scope")
)

// TokenPrefix marks GoMnom API tokens so secret scanners can find leaks.
const TokenPrefix = "gmn_"

// Token lifetimes.
const (
	DefaultTokenDays = 90
	MaxTokenDays     = 365
)

func validServiceName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 60 {
		return "", invalid("/name", "must be 1 to 60 characters")
	}
	return name, nil
}

func validScopes(in []string) ([]string, error) {
	out := slices.Clone(in)
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) == 0 {
		return nil, invalid("/scopes", "choose at least one scope")
	}
	for _, s := range out {
		if !slices.Contains(Scopes, s) {
			return nil, invalid("/scopes", "unknown scope "+s)
		}
	}
	return out, nil
}

func tokenDays(days int) (int, error) {
	if days == 0 {
		return DefaultTokenDays, nil
	}
	if days < 1 || days > MaxTokenDays {
		return 0, invalid("/expiresInDays", "must be between 1 and 365")
	}
	return days, nil
}

// issueToken revokes existing tokens of the account and stores a new one.
func (s *Service) issueToken(ctx context.Context, tx *sql.Tx, accountID string, days int, now time.Time) (string, error) {
	if err := storage.RevokeServiceTokens(ctx, tx, accountID, now); err != nil {
		return "", err
	}
	token := auth.NewToken(TokenPrefix)
	hint := token[:len(TokenPrefix)+6]
	err := storage.InsertServiceToken(ctx, tx, storage.NewID(), accountID, auth.HashToken(token), hint, now, now.Add(time.Duration(days)*24*time.Hour))
	return token, err
}

// CreateServiceAccount creates an account with a first token (shown once).
func (s *Service) CreateServiceAccount(ctx context.Context, sess storage.Session, householdID, name string, scopes []string, days int) (storage.ServiceAccount, string, error) {
	var acc storage.ServiceAccount
	var token string
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, sess.UserID, household.PermManageTokens); err != nil {
			return err
		}
		if err := s.RequireRecentAuth(sess); err != nil {
			return err
		}
		n, err := validServiceName(name)
		if err != nil {
			return err
		}
		sc, err := validScopes(scopes)
		if err != nil {
			return err
		}
		d, err := tokenDays(days)
		if err != nil {
			return err
		}
		acc = storage.ServiceAccount{ID: storage.NewID(), HouseholdID: householdID, Name: n, Scopes: sc, CreatedBy: sess.UserID, CreatedAt: now, UpdatedAt: now}
		if err := storage.InsertServiceAccount(ctx, tx, acc); err != nil {
			return err
		}
		if token, err = s.issueToken(ctx, tx, acc.ID, d, now); err != nil {
			return err
		}
		if err := storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: sess.UserID, Action: "service_account.created",
			TargetType: "service_account", TargetID: acc.ID, Details: map[string]any{"scopes": sc, "days": d}, CreatedAt: now}); err != nil {
			return err
		}
		acc, err = storage.GetServiceAccount(ctx, tx, householdID, acc.ID)
		return err
	})
	return acc, token, err
}

// ServiceAccounts lists a household's accounts (owners and admins).
func (s *Service) ServiceAccounts(ctx context.Context, userID, householdID string) ([]storage.ServiceAccount, error) {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermManageTokens); err != nil {
		return nil, err
	}
	return storage.ListServiceAccounts(ctx, s.db.R, householdID)
}

// UpdateServiceAccount renames an account or changes its scopes. Changing
// scopes takes effect for the current token immediately and needs a recent
// sign-in.
func (s *Service) UpdateServiceAccount(ctx context.Context, sess storage.Session, householdID, id string, name *string, scopes *[]string) (storage.ServiceAccount, error) {
	var acc storage.ServiceAccount
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, sess.UserID, household.PermManageTokens); err != nil {
			return err
		}
		cur, err := storage.GetServiceAccount(ctx, tx, householdID, id)
		if err != nil {
			return err
		}
		details := map[string]any{}
		if name != nil {
			if cur.Name, err = validServiceName(*name); err != nil {
				return err
			}
			details["name"] = cur.Name
		}
		if scopes != nil {
			if err := s.RequireRecentAuth(sess); err != nil {
				return err
			}
			previous := cur.Scopes
			if cur.Scopes, err = validScopes(*scopes); err != nil {
				return err
			}
			details["scopes"], details["previousScopes"] = cur.Scopes, previous
		}
		cur.UpdatedAt = now
		if err := storage.UpdateServiceAccount(ctx, tx, cur); err != nil {
			return err
		}
		if err := storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: sess.UserID, Action: "service_account.updated",
			TargetType: "service_account", TargetID: id, Details: details, CreatedAt: now}); err != nil {
			return err
		}
		acc, err = storage.GetServiceAccount(ctx, tx, householdID, id)
		return err
	})
	return acc, err
}

// RotateServiceToken replaces the account's token; the old one stops
// working immediately.
func (s *Service) RotateServiceToken(ctx context.Context, sess storage.Session, householdID, id string, days int) (storage.ServiceAccount, string, error) {
	var acc storage.ServiceAccount
	var token string
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, sess.UserID, household.PermManageTokens); err != nil {
			return err
		}
		if _, err := storage.GetServiceAccount(ctx, tx, householdID, id); err != nil {
			return err
		}
		if err := s.RequireRecentAuth(sess); err != nil {
			return err
		}
		d, err := tokenDays(days)
		if err != nil {
			return err
		}
		if token, err = s.issueToken(ctx, tx, id, d, now); err != nil {
			return err
		}
		if err := storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: sess.UserID, Action: "service_account.token_rotated",
			TargetType: "service_account", TargetID: id, Details: map[string]any{"days": d}, CreatedAt: now}); err != nil {
			return err
		}
		acc, err = storage.GetServiceAccount(ctx, tx, householdID, id)
		return err
	})
	return acc, token, err
}

// DeleteServiceAccount removes an account and invalidates its tokens.
func (s *Service) DeleteServiceAccount(ctx context.Context, userID, householdID, id string) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, userID, household.PermManageTokens); err != nil {
			return err
		}
		if err := storage.DeleteServiceAccount(ctx, tx, householdID, id); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: userID, Action: "service_account.deleted",
			TargetType: "service_account", TargetID: id, CreatedAt: now})
	})
}

// AuthenticateToken resolves a bearer token. The use time is written at
// most once per minute.
func (s *Service) AuthenticateToken(ctx context.Context, token string) (storage.ServiceToken, error) {
	if !strings.HasPrefix(token, TokenPrefix) || len(token) > 128 {
		return storage.ServiceToken{}, ErrInvalidToken
	}
	now := s.now()
	t, err := storage.GetServiceTokenByHash(ctx, s.db.R, auth.HashToken(token), now)
	if errors.Is(err, storage.ErrNotFound) {
		return t, ErrInvalidToken
	}
	if err != nil {
		return t, err
	}
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) >= time.Minute {
		if err := storage.TouchServiceToken(ctx, s.db.W, t.ID, now); err != nil {
			s.log.WarnContext(ctx, "touch service token", "error", err.Error())
		}
	}
	return t, nil
}

// HouseholdForService returns the household of a service token that holds
// scope. Other households are invisible (ErrNotFound).
func (s *Service) HouseholdForService(ctx context.Context, t storage.ServiceToken, householdID, scope string) (Household, error) {
	if t.Account.HouseholdID != householdID {
		return Household{}, ErrNotFound
	}
	if !slices.Contains(t.Account.Scopes, scope) {
		return Household{}, ErrInsufficientScope
	}
	if t.OnBehalfOf != "" {
		if _, err := s.membership(ctx, s.db.R, householdID, t.OnBehalfOf, household.PermRead); err != nil {
			return Household{}, err
		}
	}
	h, err := storage.GetHousehold(ctx, s.db.R, householdID)
	if err != nil {
		return Household{}, err
	}
	return decodeHousehold(h)
}
