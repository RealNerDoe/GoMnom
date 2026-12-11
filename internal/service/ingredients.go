// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Limits for ingredient endpoints.
const (
	MaxCustomIngredients = 500
	MaxMatchItems        = 100
	maxMatchTextLen      = 200
)

// ErrBuiltinReadOnly is returned when changing a built-in ingredient.
var ErrBuiltinReadOnly = errors.New("built-in ingredients cannot be changed")

// Actor is whoever calls a household-scoped use case: a signed-in member
// or a service account token. Exactly one of the fields is set.
type Actor struct {
	UserID   string
	Token    *storage.ServiceToken
	operator bool // command line: the operator owns the database anyway
}

// UserActor and TokenActor build actors.
func UserActor(userID string) Actor           { return Actor{UserID: userID} }
func TokenActor(t storage.ServiceToken) Actor { return Actor{Token: &t} }
func (a Actor) audit(e storage.AuditEvent) storage.AuditEvent {
	if a.Token != nil {
		if e.Details == nil {
			e.Details = map[string]any{}
		}
		if a.Token.OnBehalfOf != "" {
			e.ActorUserID = a.Token.OnBehalfOf
			e.Details["via"] = a.Token.Account.Name
			e.Details["oauthGrant"] = a.Token.Account.ID
			return e
		}
		e.Details["serviceAccount"] = a.Token.Account.ID
		return e
	}
	if a.operator {
		if e.Details == nil {
			e.Details = map[string]any{}
		}
		e.Details["via"] = "cli"
	}
	e.ActorUserID = a.UserID
	return e
}

// access checks that the actor may act in the household: members need
// perm, tokens need scope. Foreign households are not found.
func (s *Service) access(ctx context.Context, q storage.Querier, a Actor, householdID string, perm household.Permission, scope string) error {
	if a.operator {
		_, err := storage.GetHousehold(ctx, q, householdID)
		return err
	}
	if a.Token != nil {
		if a.Token.Account.HouseholdID != householdID {
			return ErrNotFound
		}
		if !slices.Contains(a.Token.Account.Scopes, scope) {
			return ErrInsufficientScope
		}
		if a.Token.OnBehalfOf != "" {
			// A delegated token never exceeds the person's role.
			_, err := s.membership(ctx, q, householdID, a.Token.OnBehalfOf, perm)
			return err
		}
		return nil
	}
	if a.UserID == "" {
		return ErrUnauthenticated
	}
	_, err := s.membership(ctx, q, householdID, a.UserID, perm)
	return err
}

// SyncCatalog writes the embedded built-in catalog and the bundled
// nutrition data to the database if they changed since the last start.
func (s *Service) SyncCatalog(ctx context.Context) error {
	ings, digest, err := catalog.Builtin()
	if err != nil {
		return err
	}
	err = s.db.WithTx(ctx, func(tx *sql.Tx) error {
		changed, err := storage.SyncBuiltinIngredients(ctx, tx, ings, digest, s.now())
		if changed {
			s.log.InfoContext(ctx, "ingredient catalog updated", "ingredients", len(ings))
		}
		return err
	})
	if err != nil {
		return err
	}
	return s.syncBundledNutrition(ctx)
}

// Ingredients lists the built-in catalog (without retired entries) and
// the household's own ingredients.
func (s *Service) Ingredients(ctx context.Context, a Actor, householdID string) ([]catalog.Ingredient, error) {
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return nil, err
	}
	all, err := storage.ListIngredients(ctx, s.db.R, householdID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(i catalog.Ingredient) bool { return i.Retired }), nil
}

// Ingredient returns one ingredient, including retired built-ins.
func (s *Service) Ingredient(ctx context.Context, a Actor, householdID, id string) (catalog.Ingredient, error) {
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return catalog.Ingredient{}, err
	}
	return storage.GetIngredient(ctx, s.db.R, householdID, id)
}

// CreateIngredient adds a custom ingredient to the household. Members and
// tokens with recipes:write may do so (recipes need ingredients).
func (s *Service) CreateIngredient(ctx context.Context, a Actor, householdID string, in catalog.Ingredient) (catalog.Ingredient, error) {
	var out catalog.Ingredient
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.access(ctx, tx, a, householdID, household.PermRead, ScopeRecipesWrite); err != nil {
			return err
		}
		if err := catalog.Validate(&in); err != nil {
			return toValidation(err)
		}
		n, err := storage.CountCustomIngredients(ctx, tx, householdID)
		if err != nil {
			return err
		}
		if n >= MaxCustomIngredients {
			return invalid("", fmt.Sprintf("a household can have at most %d own ingredients", MaxCustomIngredients))
		}
		in.ID, in.HouseholdID, in.Retired, in.Version, in.CreatedAt, in.UpdatedAt = storage.NewID(), householdID, false, 1, now, now
		if err := storage.InsertIngredient(ctx, tx, in, a.UserID); err != nil {
			return err
		}
		if err := storage.InsertAudit(ctx, tx, a.audit(storage.AuditEvent{HouseholdID: householdID, Action: "ingredient.created",
			TargetType: "ingredient", TargetID: in.ID, Details: map[string]any{"name": in.Name.For("de")}, CreatedAt: now})); err != nil {
			return err
		}
		out, err = storage.GetIngredient(ctx, tx, householdID, in.ID)
		return err
	})
	return out, err
}

// IngredientPatch holds the fields to change; nil fields stay.
type IngredientPatch struct {
	Name          *catalog.Names
	Synonyms      *[]string
	Dimension     *quantity.Dimension
	Category      *string
	GramsPerPiece *string // "" clears the value
	DensityGPerML *string
	Packages      *[]catalog.Package
	Allergens     *[]string
	ExcludesDiets *[]string
	Purchased     *bool
}

// UpdateIngredient changes a custom ingredient if expectedVersion is
// current. Built-ins are read-only.
func (s *Service) UpdateIngredient(ctx context.Context, a Actor, householdID, id string, pre Precondition, p IngredientPatch) (catalog.Ingredient, error) {
	var out catalog.Ingredient
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.access(ctx, tx, a, householdID, household.PermRead, ScopeRecipesWrite); err != nil {
			return err
		}
		cur, err := storage.GetIngredient(ctx, tx, householdID, id)
		if err != nil {
			return err
		}
		if cur.Builtin() {
			return ErrBuiltinReadOnly
		}
		if err := pre.check(cur.Version); err != nil {
			return err
		}
		if err := applyIngredientPatch(&cur, p); err != nil {
			return err
		}
		if err := catalog.Validate(&cur); err != nil {
			return toValidation(err)
		}
		if err := storage.UpdateIngredient(ctx, tx, cur, cur.Version, now); err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return ErrVersionMismatch
			}
			return err
		}
		if err := storage.InsertAudit(ctx, tx, a.audit(storage.AuditEvent{HouseholdID: householdID, Action: "ingredient.updated",
			TargetType: "ingredient", TargetID: id, CreatedAt: now})); err != nil {
			return err
		}
		out, err = storage.GetIngredient(ctx, tx, householdID, id)
		return err
	})
	return out, err
}

func applyIngredientPatch(cur *catalog.Ingredient, p IngredientPatch) error {
	if p.Name != nil {
		cur.Name = *p.Name
	}
	if p.Synonyms != nil {
		cur.Synonyms = *p.Synonyms
	}
	if p.Dimension != nil {
		cur.Dimension = *p.Dimension
	}
	if p.Category != nil {
		cur.Category = *p.Category
	}
	var err error
	if p.GramsPerPiece != nil {
		if cur.GramsPerPiece, err = optionalRat(*p.GramsPerPiece); err != nil {
			return invalid("/gramsPerPiece", "must be a number such as 110, 0.5 or 1/3")
		}
	}
	if p.DensityGPerML != nil {
		if cur.DensityGPerML, err = optionalRat(*p.DensityGPerML); err != nil {
			return invalid("/densityGPerMl", "must be a number such as 0.92 or 23/25")
		}
	}
	if p.Packages != nil {
		cur.Packages = *p.Packages
	}
	if p.Allergens != nil {
		cur.Allergens = *p.Allergens
	}
	if p.ExcludesDiets != nil {
		cur.ExcludesDiets = *p.ExcludesDiets
	}
	if p.Purchased != nil {
		cur.Purchased = *p.Purchased
	}
	return nil
}

func optionalRat(s string) (*big.Rat, error) {
	if s == "" {
		return nil, nil
	}
	return catalog.ParseRat(&s)
}

// DeleteIngredient removes a custom ingredient that no current recipe
// version uses (409 otherwise). Older versions keep the line's text and
// show it as unmapped.
func (s *Service) DeleteIngredient(ctx context.Context, a Actor, householdID, id string) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.access(ctx, tx, a, householdID, household.PermRead, ScopeRecipesWrite); err != nil {
			return err
		}
		cur, err := storage.GetIngredient(ctx, tx, householdID, id)
		if err != nil {
			return err
		}
		if cur.Builtin() {
			return ErrBuiltinReadOnly
		}
		inUse, err := storage.IngredientInUse(ctx, tx, householdID, id)
		if err != nil {
			return err
		}
		if inUse {
			return ErrIngredientInUse
		}
		if err := storage.DeleteIngredientData(ctx, tx, householdID, id); err != nil {
			return err
		}
		if err := storage.DeleteIngredient(ctx, tx, householdID, id); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, a.audit(storage.AuditEvent{HouseholdID: householdID, Action: "ingredient.deleted",
			TargetType: "ingredient", TargetID: id, Details: map[string]any{"name": cur.Name.For("de")}, CreatedAt: now}))
	})
}

// MatchItem is one text to match, optionally with the unit it is
// measured in.
type MatchItem struct {
	Text string
	Unit quantity.Unit
}

// MatchIngredients matches ingredient texts against the catalog and the
// household's ingredients.
func (s *Service) MatchIngredients(ctx context.Context, a Actor, householdID string, items []MatchItem) ([]catalog.Result, error) {
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return nil, err
	}
	if len(items) == 0 || len(items) > MaxMatchItems {
		return nil, invalid("/items", fmt.Sprintf("send 1 to %d items", MaxMatchItems))
	}
	for n, it := range items {
		if len(it.Text) > maxMatchTextLen {
			return nil, invalid(fmt.Sprintf("/items/%d/text", n), fmt.Sprintf("must be at most %d bytes", maxMatchTextLen))
		}
		if it.Unit != "" && !it.Unit.Valid() {
			return nil, invalid(fmt.Sprintf("/items/%d/unit", n), "unknown unit")
		}
	}
	ings, err := s.Ingredients(ctx, a, householdID)
	if err != nil {
		return nil, err
	}
	m := catalog.NewMatcher(ings)
	out := make([]catalog.Result, len(items))
	for n, it := range items {
		out[n] = m.Match(it.Text, it.Unit)
	}
	return out, nil
}
