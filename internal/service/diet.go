// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// MaxExcludedIngredients bounds a member's personal exclusions (ADR 0012).
const MaxExcludedIngredients = 50

// ExcludedIngredient is an excluded catalog ingredient with its names.
type ExcludedIngredient struct {
	ID    string
	Names catalog.Names
}

// Diet is a person's private hard rules: allergens and excluded
// ingredients. They belong to the account and apply in every household.
type Diet struct {
	Allergens []string
	Excluded  []ExcludedIngredient
}

// findIngredient looks an ingredient up among the built-ins and the own
// ingredients of the user's households.
func findIngredient(ctx context.Context, q storage.Querier, households []storage.HouseholdSummary, id string) (catalog.Ingredient, bool) {
	if ing, err := storage.GetIngredient(ctx, q, "", id); err == nil {
		return ing, true
	}
	for _, h := range households {
		if ing, err := storage.GetIngredient(ctx, q, h.ID, id); err == nil {
			return ing, true
		}
	}
	return catalog.Ingredient{}, false
}

func (s *Service) loadDiet(ctx context.Context, q storage.Querier, userID string) (Diet, error) {
	allergens, excluded, err := storage.GetUserDiet(ctx, q, userID)
	if err != nil {
		return Diet{}, err
	}
	households, err := storage.ListUserHouseholds(ctx, q, userID)
	if err != nil {
		return Diet{}, err
	}
	d := Diet{Allergens: allergens, Excluded: []ExcludedIngredient{}}
	for _, id := range excluded {
		ing, ok := findIngredient(ctx, q, households, id)
		if !ok {
			// A household's own ingredient of a household the member left:
			// kept, but shown by its ID.
			d.Excluded = append(d.Excluded, ExcludedIngredient{ID: id})
			continue
		}
		d.Excluded = append(d.Excluded, ExcludedIngredient{ID: id, Names: ing.Name})
	}
	return d, nil
}

// MyDiet returns the signed-in member's allergens and exclusions.
func (s *Service) MyDiet(ctx context.Context, userID string) (Diet, error) {
	return s.loadDiet(ctx, s.db.R, userID)
}

// SetMyDiet replaces the member's allergens and excluded ingredients. Only
// the member changes them; the audit log notes the change, never the
// values (health data).
func (s *Service) SetMyDiet(ctx context.Context, userID string, allergens, excluded []string) (Diet, error) {
	list, err := household.ValidateAllergens(allergens)
	if err != nil {
		return Diet{}, toValidation(err)
	}
	ids := slices.Clone(excluded)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) > MaxExcludedIngredients {
		return Diet{}, invalid("/excludedIngredients", fmt.Sprintf("at most %d ingredients", MaxExcludedIngredients))
	}
	now := s.now()
	err = s.db.WithTx(ctx, func(tx *sql.Tx) error {
		households, err := storage.ListUserHouseholds(ctx, tx, userID)
		if err != nil {
			return err
		}
		var e ValidationError
		for i, id := range ids {
			if _, ok := findIngredient(ctx, tx, households, id); !ok {
				e.Fields = append(e.Fields, FieldError{fmt.Sprintf("/excludedIngredients/%d", i), "unknown ingredient"})
			}
		}
		if len(e.Fields) > 0 {
			return &e
		}
		if err := storage.SetUserDiet(ctx, tx, userID, list, ids); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{ActorUserID: userID, Action: "account.diet_changed",
			TargetType: "user", TargetID: userID, Details: map[string]any{"allergens": "changed", "excludedIngredients": len(ids)}, CreatedAt: now})
	})
	if err != nil {
		return Diet{}, err
	}
	return s.loadDiet(ctx, s.db.R, userID)
}
