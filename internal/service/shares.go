// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Sharing recipes by invitation (ADR 0015).
const (
	RecipeSharePrefix     = "gms_"
	DefaultShareDays      = 14
	MaxShareDays          = 30
	MaxOpenRecipeShares   = 100 // per household
	maxShareTokenLen      = 128
	shareCreateBurst      = 20
	shareAcceptBurst      = 30
	sharePreviewFailBurst = 20
)

// Sharing errors.
var (
	ErrShareInvalid      = errors.New("recipe invitation is unknown, revoked or expired")
	ErrShareOwnHousehold = errors.New("this household shares the recipe; the original is already here")
)

// AlreadyCopiedError means the target household already has a copy of
// this recipe version.
type AlreadyCopiedError struct{ RecipeID string }

func (e *AlreadyCopiedError) Error() string { return "this household already has a copy of the recipe" }

type shareRuntime struct {
	create, accept, preview *auth.Limiter
}

func newShareRuntime(now func() time.Time) *shareRuntime {
	return &shareRuntime{
		create:  auth.NewLimiter(shareCreateBurst, 3*time.Minute, now),
		accept:  auth.NewLimiter(shareAcceptBurst, 2*time.Minute, now),
		preview: auth.NewLimiter(sharePreviewFailBurst, time.Minute, now),
	}
}

func (s *Service) shareLimits() *shareRuntime { return s.shares }

// CreateRecipeShare creates an invitation for the current version of a
// recipe and returns its token, which is shown once and never stored.
// Allowed to whoever may export the household (owners and admins).
func (s *Service) CreateRecipeShare(ctx context.Context, userID, householdID, recipeID string, days int, includeSource bool) (storage.RecipeShare, string, error) {
	var sh storage.RecipeShare
	token := auth.NewToken(RecipeSharePrefix)
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		// Tenant check first: foreign households answer 404, never 422.
		if _, err := s.membership(ctx, tx, householdID, userID, household.PermExport); err != nil {
			return err
		}
		r, err := storage.GetRecipe(ctx, tx, householdID, recipeID, userID)
		if err != nil {
			return err
		}
		if days == 0 {
			days = DefaultShareDays
		}
		if days < 1 || days > MaxShareDays {
			return invalid("/expiresInDays", "must be between 1 and 30")
		}
		open, err := storage.CountOpenRecipeShares(ctx, tx, householdID, now)
		if err != nil {
			return err
		}
		if open >= MaxOpenRecipeShares {
			return &QuotaError{Quota: "open recipe invitations", Limit: MaxOpenRecipeShares}
		}
		if ok, wait := s.shareLimits().create.Allow(userID); !ok {
			return &RateLimitedError{Wait: wait}
		}
		sh = storage.RecipeShare{ID: storage.NewID(), TokenHash: auth.HashToken(token), HouseholdID: householdID, RecipeID: r.ID,
			RecipeVersion: r.CurrentVersion, IncludeSource: includeSource, CreatedBy: userID, CreatedAt: now,
			ExpiresAt: now.Add(time.Duration(days) * 24 * time.Hour)}
		if err := storage.InsertRecipeShare(ctx, tx, sh); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: userID, Action: "recipe.share_created",
			TargetType: "recipe", TargetID: r.ID, Details: map[string]any{"title": r.Title, "version": r.CurrentVersion, "days": days, "share": sh.ID},
			CreatedAt: now})
	})
	if err != nil {
		return sh, "", err
	}
	sh, err = storage.GetRecipeShare(ctx, s.db.R, householdID, recipeID, sh.ID)
	return sh, token, err
}

// RecipeShares lists the invitations of a recipe (owners and admins).
func (s *Service) RecipeShares(ctx context.Context, userID, householdID, recipeID string) ([]storage.RecipeShare, error) {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermExport); err != nil {
		return nil, err
	}
	if _, err := storage.GetRecipe(ctx, s.db.R, householdID, recipeID, userID); err != nil {
		return nil, err
	}
	return storage.ListRecipeShares(ctx, s.db.R, householdID, recipeID, s.now())
}

// RevokeRecipeShare ends an invitation. Allowed to its creator and to
// owners and admins; copies already made stay.
func (s *Service) RevokeRecipeShare(ctx context.Context, userID, householdID, recipeID, id string) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		m, err := s.membership(ctx, tx, householdID, userID, household.PermRead)
		if err != nil {
			return err
		}
		sh, err := storage.GetRecipeShare(ctx, tx, householdID, recipeID, id)
		if err != nil {
			return err
		}
		if sh.CreatedBy != userID && !household.Role(m.Role).Can(household.PermExport) {
			return ErrForbidden
		}
		if err := storage.RevokeRecipeShare(ctx, tx, householdID, recipeID, id, now); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: userID, Action: "recipe.share_revoked",
			TargetType: "recipe", TargetID: recipeID, Details: map[string]any{"share": id}, CreatedAt: now})
	})
}

// usableShare resolves a token to an invitation whose recipe still exists.
func (s *Service) usableShare(ctx context.Context, q storage.Querier, token string) (storage.RecipeShare, error) {
	if len(token) <= len(RecipeSharePrefix) || len(token) > maxShareTokenLen || token[:len(RecipeSharePrefix)] != RecipeSharePrefix {
		return storage.RecipeShare{}, ErrShareInvalid
	}
	sh, err := storage.GetRecipeShareByTokenHash(ctx, q, auth.HashToken(token))
	if errors.Is(err, storage.ErrNotFound) || (err == nil && !sh.Usable(s.now())) {
		return sh, ErrShareInvalid
	}
	if err != nil {
		return sh, err
	}
	hh, deleted, err := storage.GetRecipeAnyState(ctx, q, sh.RecipeID)
	if errors.Is(err, storage.ErrNotFound) || (err == nil && (deleted || hh != sh.HouseholdID)) {
		return sh, ErrShareInvalid
	}
	return sh, err
}

// sharedContent is the shared version as the receiving side may see it:
// household-specific ingredients of the sharing household lose their ID
// (the name stays), and the source only if the invitation includes it.
func (s *Service) sharedContent(ctx context.Context, q storage.Querier, sh storage.RecipeShare) (recipe.Content, recipe.Lookup, error) {
	var c recipe.Content
	v, err := storage.GetRecipeVersion(ctx, q, sh.RecipeID, sh.RecipeVersion)
	if err != nil {
		return c, nil, err
	}
	if err := json.Unmarshal(v.Content, &c); err != nil {
		return c, nil, err
	}
	if !sh.IncludeSource {
		c.Source = nil
	}
	lookup, err := lookupFor(ctx, q, sh.HouseholdID)
	if err != nil {
		return c, nil, err
	}
	return c, lookup, nil
}

// ShareTarget is one of the viewer's households as a possible target.
type ShareTarget struct {
	HouseholdID  string
	Name         string
	Own          bool   // the sharing household itself
	ExistingCopy string // ID of a copy already saved there
}

// SharePreview is what a signed-in person sees before saving a copy.
type SharePreview struct {
	SharedBy  string // name of the sharing household
	Content   recipe.Content
	Derived   recipe.Derived
	ExpiresAt time.Time
	Targets   []ShareTarget
}

// PreviewRecipeShare shows the shared recipe version. Invalid tokens are
// rate limited per person, so tokens cannot be probed.
func (s *Service) PreviewRecipeShare(ctx context.Context, userID, token string) (SharePreview, error) {
	var p SharePreview
	if ok, wait := s.shareLimits().preview.Peek(userID); !ok {
		return p, &RateLimitedError{Wait: wait}
	}
	sh, err := s.usableShare(ctx, s.db.R, token)
	if errors.Is(err, ErrShareInvalid) {
		s.shareLimits().preview.Allow(userID)
	}
	if err != nil {
		return p, err
	}
	c, lookup, err := s.sharedContent(ctx, s.db.R, sh)
	if err != nil {
		return p, err
	}
	h, err := storage.GetHousehold(ctx, s.db.R, sh.HouseholdID)
	if err != nil {
		return p, err
	}
	p.SharedBy, p.ExpiresAt = h.Name, sh.ExpiresAt
	p.Derived = recipe.Derive(c, lookup)
	p.Content = hideForeignIngredients(c, lookup)
	hs, err := storage.ListUserHouseholds(ctx, s.db.R, userID)
	if err != nil {
		return p, err
	}
	for _, x := range hs {
		t := ShareTarget{HouseholdID: x.ID, Name: x.Name, Own: x.ID == sh.HouseholdID}
		if id, err := storage.FindCopy(ctx, s.db.R, x.ID, sh.RecipeID, sh.RecipeVersion); err == nil {
			t.ExistingCopy = id
		} else if !errors.Is(err, storage.ErrNotFound) {
			return p, err
		}
		p.Targets = append(p.Targets, t)
	}
	return p, nil
}

// hideForeignIngredients removes the IDs of the sharing household's own
// ingredients; the receiving side cannot resolve them anyway.
func hideForeignIngredients(c recipe.Content, lookup recipe.Lookup) recipe.Content {
	lines := make([]recipe.Line, len(c.Ingredients))
	for i, l := range c.Ingredients {
		if ing, ok := lookup(l.IngredientID); ok && !ing.Builtin() {
			l.IngredientID = ""
		}
		lines[i] = l
	}
	c.Ingredients = lines
	return c
}

// mapForTarget keeps built-in ingredients and matches the sharing
// household's own ingredients by name against the target's ingredients.
// Lines without a confident match become unmapped lines, as after an
// import; no ingredients are created in the target.
func mapForTarget(c recipe.Content, source recipe.Lookup, target []catalog.Ingredient) recipe.Content {
	m := catalog.NewMatcher(target)
	visible := make(map[string]bool, len(target))
	for _, i := range target {
		visible[i.ID] = true
	}
	lines := make([]recipe.Line, len(c.Ingredients))
	for i, l := range c.Ingredients {
		ing, ok := source(l.IngredientID)
		switch {
		case l.IngredientID == "":
		case ok && ing.Builtin() && visible[ing.ID]:
		case ok && !ing.Builtin():
			l.IngredientID = ""
			for _, name := range []string{ing.Name.De, ing.Name.En} {
				if name == "" {
					continue
				}
				if res := m.Match(name, l.Unit); res.Confident && res.Candidates[0].Ingredient.Accepts(l.Unit) {
					l.IngredientID = res.Candidates[0].Ingredient.ID
					break
				}
			}
		default:
			l.IngredientID = ""
		}
		lines[i] = l
	}
	c.Ingredients = lines
	return c
}

// AcceptRecipeShare saves an independent copy of the shared version in
// one of the person's households and returns the new recipe's ID.
func (s *Service) AcceptRecipeShare(ctx context.Context, userID, token, targetID string) (string, error) {
	var view RecipeView
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		// Membership first: households of others answer 404.
		if _, err := s.membership(ctx, tx, targetID, userID, household.PermRead); err != nil {
			return err
		}
		sh, err := s.usableShare(ctx, tx, token)
		if err != nil {
			return err
		}
		if targetID == sh.HouseholdID {
			return ErrShareOwnHousehold
		}
		if id, err := storage.FindCopy(ctx, tx, targetID, sh.RecipeID, sh.RecipeVersion); err == nil {
			return &AlreadyCopiedError{RecipeID: id}
		} else if !errors.Is(err, storage.ErrNotFound) {
			return err
		}
		if ok, wait := s.shareLimits().accept.Allow(userID); !ok {
			return &RateLimitedError{Wait: wait}
		}
		c, source, err := s.sharedContent(ctx, tx, sh)
		if err != nil {
			return err
		}
		target, err := storage.ListIngredients(ctx, tx, targetID)
		if err != nil {
			return err
		}
		c = mapForTarget(c, source, target)
		from, err := storage.GetHousehold(ctx, tx, sh.HouseholdID)
		if err != nil {
			return err
		}
		note := "Shared by " + from.Name
		if u, err := storage.GetUser(ctx, tx, userID); err == nil && u.Locale == "de" {
			note = "Geteilt von " + from.Name
		}
		a := UserActor(userID)
		copied := &copyOrigin{recipeID: sh.RecipeID, version: sh.RecipeVersion, sharedBy: from.Name}
		if err := s.createRecipeWith(ctx, tx, a, targetID, c, OriginShared, truncate(note, maxVersionNote), now, &view, copied); err != nil {
			return err
		}
		// Single use: the link ends with this copy (ADR 0015).
		if err := storage.CloseRecipeShare(ctx, tx, sh.ID, true, now); err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return ErrShareInvalid
			}
			return err
		}
		// Only the receiving household's log records the copy (ADR 0015).
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: targetID, ActorUserID: userID, Action: "recipe.copied",
			TargetType: "recipe", TargetID: view.Recipe.ID, Details: map[string]any{"title": c.Title, "sharedBy": from.Name}, CreatedAt: now})
	})
	return view.Recipe.ID, err
}

// DeclineRecipeShare ends a link without saving a copy. The sharing
// household sees that it was declined, not by whom.
func (s *Service) DeclineRecipeShare(ctx context.Context, userID, token string) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		sh, err := s.usableShare(ctx, tx, token)
		if err != nil {
			return err
		}
		if ok, wait := s.shareLimits().accept.Allow(userID); !ok {
			return &RateLimitedError{Wait: wait}
		}
		err = storage.CloseRecipeShare(ctx, tx, sh.ID, false, now)
		if errors.Is(err, storage.ErrNotFound) {
			return ErrShareInvalid
		}
		return err
	})
}
