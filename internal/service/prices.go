// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RealNerDoe/GoMnom/internal/estimate"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Currency of all prices. Households track prices in euro cents.
const Currency = "EUR"

// Limits for prices and nutrition data.
const (
	maxPriceCents = 100_000_00
	maxStoreLen   = 60
	maxSourceLen  = 80
)

// PriceInput is a price observation entered by a member.
type PriceInput struct {
	Cents      int64
	Amount     string
	Unit       quantity.Unit
	Store      string
	ObservedOn string // ISO date; empty means today
}

func (s *Service) validPrice(in PriceInput) (estimate.Price, error) {
	var p estimate.Price
	if in.Cents < 0 || in.Cents > maxPriceCents {
		return p, invalid("/priceCents", "must be between 0 and 10000000")
	}
	a, err := quantity.ParseAmount(in.Amount)
	if err != nil || a.Sign() <= 0 {
		return p, invalid("/amount", "must be a positive number such as 500 or 1.5")
	}
	if !slices.Contains(estimate.PriceUnits, in.Unit) {
		return p, invalid("/unit", "must be g, kg, ml, l, piece, can, pack or bunch")
	}
	store := strings.TrimSpace(in.Store)
	if utf8.RuneCountInString(store) > maxStoreLen || strings.ContainsAny(store, "\n\r\t") {
		return p, invalid("/store", "must be a single line of at most 60 characters")
	}
	day := strings.TrimSpace(in.ObservedOn)
	today := s.now().Format(time.DateOnly)
	if day == "" {
		day = today
	}
	d, err := time.Parse(time.DateOnly, day)
	if err != nil || day > s.now().AddDate(0, 0, 1).Format(time.DateOnly) || d.Year() < 2000 {
		return p, invalid("/observedOn", "must be a date (YYYY-MM-DD), not in the future")
	}
	return estimate.Price{Cents: in.Cents, Amount: a, Unit: in.Unit, Store: store, ObservedOn: day}, nil
}

// AddPrice records what the household paid for an ingredient.
func (s *Service) AddPrice(ctx context.Context, userID, householdID, ingredientID string, in PriceInput) (storage.PriceEntry, error) {
	var out storage.PriceEntry
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, userID, household.PermRead); err != nil {
			return err
		}
		if _, err := storage.GetIngredient(ctx, tx, householdID, ingredientID); err != nil {
			return err
		}
		p, err := s.validPrice(in)
		if err != nil {
			return err
		}
		out = storage.PriceEntry{ID: storage.NewID(), HouseholdID: householdID, IngredientID: ingredientID, Price: p, CreatedBy: userID, CreatedAt: s.now()}
		return storage.InsertPrice(ctx, tx, out)
	})
	return out, err
}

// CurrentPrices returns the newest price per ingredient.
func (s *Service) CurrentPrices(ctx context.Context, a Actor, householdID string) (map[string]storage.PriceEntry, error) {
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return nil, err
	}
	return storage.CurrentPrices(ctx, s.db.R, householdID)
}

// PriceHistory lists the prices of an ingredient, newest first.
func (s *Service) PriceHistory(ctx context.Context, a Actor, householdID, ingredientID string) ([]storage.PriceEntry, error) {
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return nil, err
	}
	if _, err := storage.GetIngredient(ctx, s.db.R, householdID, ingredientID); err != nil {
		return nil, err
	}
	return storage.PriceHistory(ctx, s.db.R, householdID, ingredientID)
}

// DeletePrice removes a price observation (e.g. a typo).
func (s *Service) DeletePrice(ctx context.Context, userID, householdID, priceID string) error {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermRead); err != nil {
		return err
	}
	return storage.DeletePrice(ctx, s.db.W, householdID, priceID)
}

// NutritionInput is per-100-g data; nil values are unknown.
type NutritionInput struct {
	Per100g   map[string]*float64
	Source    string
	SourceRef string
	AsOf      string
}

func validNutrition(in NutritionInput, field string) (estimate.Nutrition, error) {
	out := estimate.Nutrition{Per100g: map[string]float64{}}
	for k, v := range in.Per100g {
		if !slices.Contains(estimate.Nutrients, k) {
			return out, invalid(field+"/per100g/"+k, "unknown nutrient")
		}
		if v == nil {
			continue
		}
		limit := 100.0
		if k == "kcal" {
			limit = 900
		}
		if *v < 0 || *v > limit || math.IsNaN(*v) {
			return out, invalid(field+"/per100g/"+k, fmt.Sprintf("must be between 0 and %g", limit))
		}
		out.Per100g[k] = *v
	}
	if len(out.Per100g) == 0 {
		return out, invalid(field+"/per100g", "give at least one value")
	}
	out.Source, out.SourceRef, out.AsOf = strings.TrimSpace(in.Source), strings.TrimSpace(in.SourceRef), strings.TrimSpace(in.AsOf)
	if n := utf8.RuneCountInString(out.Source); n < 1 || n > maxSourceLen || strings.ContainsAny(out.Source, "\n\r\t") {
		return out, invalid(field+"/source", "name the source in at most 80 characters, e.g. a package label")
	}
	if utf8.RuneCountInString(out.SourceRef) > maxSourceLen || strings.ContainsAny(out.SourceRef, "\n\r\t") {
		return out, invalid(field+"/sourceRef", "must be a single line of at most 80 characters")
	}
	if out.AsOf != "" {
		if _, err := time.Parse(time.DateOnly, out.AsOf); err != nil {
			if _, err := time.Parse("2006-01", out.AsOf); err != nil {
				return out, invalid(field+"/asOf", "must be YYYY-MM-DD or YYYY-MM")
			}
		}
	}
	return out, nil
}

// SetNutrition stores the household's own values for an ingredient; they
// take precedence over instance-wide data.
func (s *Service) SetNutrition(ctx context.Context, userID, householdID, ingredientID string, in NutritionInput) (storage.NutritionEntry, error) {
	var out storage.NutritionEntry
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, userID, household.PermRead); err != nil {
			return err
		}
		if _, err := storage.GetIngredient(ctx, tx, householdID, ingredientID); err != nil {
			return err
		}
		n, err := validNutrition(in, "")
		if err != nil {
			return err
		}
		n.Household = true
		out = storage.NutritionEntry{HouseholdID: householdID, IngredientID: ingredientID, Nutrition: n, UpdatedBy: userID, UpdatedAt: s.now()}
		return storage.UpsertNutrition(ctx, tx, out)
	})
	return out, err
}

// DeleteNutrition removes the household's own values; instance-wide data
// applies again.
func (s *Service) DeleteNutrition(ctx context.Context, userID, householdID, ingredientID string) error {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermRead); err != nil {
		return err
	}
	return storage.DeleteNutrition(ctx, s.db.W, householdID, ingredientID)
}

// Nutrition returns the effective data per ingredient.
func (s *Service) Nutrition(ctx context.Context, a Actor, householdID string) (map[string]storage.NutritionEntry, error) {
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return nil, err
	}
	return storage.EffectiveNutrition(ctx, s.db.R, householdID)
}

// NutritionRow is one line of an operator import.
type NutritionRow struct {
	IngredientID string
	SourceRef    string
	Per100g      map[string]*float64
}

// ImportNutritionAsOperator replaces instance-wide data for the given
// built-in ingredients in one transaction. Data with license obligations
// is imported by the operator, never bundled.
func (s *Service) ImportNutritionAsOperator(ctx context.Context, source, asOf string, rows []NutritionRow) (int, error) {
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		for i, r := range rows {
			ing, err := storage.GetIngredient(ctx, tx, "", r.IngredientID)
			if err != nil || !ing.Builtin() {
				return invalid(fmt.Sprintf("row %d", i+1), fmt.Sprintf("unknown built-in ingredient %q", r.IngredientID))
			}
			n, err := validNutrition(NutritionInput{Per100g: r.Per100g, Source: source, SourceRef: r.SourceRef, AsOf: asOf}, fmt.Sprintf("row %d", i+1))
			if err != nil {
				return err
			}
			if err := storage.UpsertNutrition(ctx, tx, storage.NutritionEntry{IngredientID: r.IngredientID, Nutrition: n, UpdatedAt: now}); err != nil {
				return err
			}
		}
		return nil
	})
	return len(rows), err
}

// RecipeEstimate is the cost and nutrition of a recipe version.
type RecipeEstimate struct {
	Servings  int
	Cost      estimate.Cost
	Nutrition estimate.NutritionResult
}

// EstimateRecipe estimates the current version of a recipe, optionally
// scaled to servings.
func (s *Service) EstimateRecipe(ctx context.Context, a Actor, householdID, recipeID string, servings int) (RecipeEstimate, error) {
	var out RecipeEstimate
	view, err := s.Recipe(ctx, a, householdID, recipeID, 0, servings)
	if err != nil {
		return out, err
	}
	lookup, err := lookupFor(ctx, s.db.R, householdID)
	if err != nil {
		return out, err
	}
	entries, err := storage.CurrentPrices(ctx, s.db.R, householdID)
	if err != nil {
		return out, err
	}
	prices := make(map[string]estimate.Price, len(entries))
	for id, e := range entries {
		prices[id] = e.Price
	}
	data, err := nutritionData(ctx, s.db.R, householdID)
	if err != nil {
		return out, err
	}
	out.Servings = view.Content.Servings
	out.Cost = estimate.RecipeCost(view.Content, lookup, prices)
	out.Nutrition = estimate.RecipeNutrition(view.Content, lookup, data)
	return out, nil
}
