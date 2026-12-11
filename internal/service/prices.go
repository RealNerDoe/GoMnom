// SPDX-License-Identifier: MPL-2.0

package service

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/estimate"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Limits for prices and nutrition data.
const (
	maxPriceMinor = 100_000_00
	maxStoreLen   = 60
	maxSourceLen  = 80
	// CatalogWritesPerDay caps writes of nutrition values and prices per AI
	// app or service account (ADR 0018).
	CatalogWritesPerDay = 500
)

// Bases of reference prices (ADR 0018).
const (
	ReferenceResearched = "researched"
	ReferenceEstimated  = "estimated"
)

func newCatalogWriteLimiter(now func() time.Time) *auth.Limiter {
	return auth.NewLimiter(CatalogWritesPerDay, 24*time.Hour/CatalogWritesPerDay, now)
}

// enteredVia names the AI app or service account behind an actor; empty
// for members in the PWA.
func (a Actor) enteredVia() string {
	if a.Token != nil {
		return a.Token.Account.Name
	}
	return ""
}

// person is the member an actor acts as, if any.
func (a Actor) person() string {
	if a.Token != nil {
		return a.Token.OnBehalfOf
	}
	return a.UserID
}

// catalogWrite checks access for a write of nutrition values or prices:
// members may always, tokens need scope and stay within the daily limit.
func (s *Service) catalogWrite(ctx context.Context, q storage.Querier, a Actor, householdID, scope string) error {
	if err := s.access(ctx, q, a, householdID, household.PermRead, scope); err != nil {
		return err
	}
	if a.Token != nil {
		if ok, wait := s.catalogWrites.Allow(a.Token.Account.ID); !ok {
			return &RateLimitedError{Wait: wait}
		}
	}
	return nil
}

// householdCurrency returns the household's profile (currency, age limits)
// and its local today.
func (s *Service) pricingContext(ctx context.Context, q storage.Querier, householdID string) (household.Profile, string, error) {
	h, loc, err := s.loadHousehold(ctx, q, householdID)
	if err != nil {
		return household.Profile{}, "", err
	}
	return h.Profile, s.now().In(loc).Format(time.DateOnly), nil
}

// ageDays is the number of days from day to today (both ISO dates).
func ageDays(day, today string) int {
	d, err1 := time.Parse(time.DateOnly, day)
	t, err2 := time.Parse(time.DateOnly, today)
	if err1 != nil || err2 != nil {
		return math.MaxInt32
	}
	return int(t.Sub(d).Hours() / 24)
}

// observationKind classifies an observation by its age; "" means too old
// to be used.
func observationKind(p household.Profile, observedOn, today string) string {
	switch age := ageDays(observedOn, today); {
	case age <= p.PriceCurrent():
		return estimate.PriceCurrent
	case age <= p.PriceOutdated():
		return estimate.PriceOutdated
	}
	return ""
}

// resolvedPrices returns, per ingredient, the price a calculation uses:
// the newest observation if it is current or outdated, otherwise the
// household's reference price (ADR 0018). Only the household's currency
// counts; there is no conversion.
func (s *Service) resolvedPrices(ctx context.Context, q storage.Querier, householdID string) (map[string]estimate.Price, string, error) {
	p, today, err := s.pricingContext(ctx, q, householdID)
	if err != nil {
		return nil, "", err
	}
	cur := p.CurrencyCode()
	obs, err := storage.CurrentPrices(ctx, q, householdID, cur)
	if err != nil {
		return nil, "", err
	}
	refs, err := storage.ReferencePrices(ctx, q, householdID, cur)
	if err != nil {
		return nil, "", err
	}
	out := make(map[string]estimate.Price, len(obs)+len(refs))
	for id, r := range refs {
		out[id] = r.Price
	}
	for id, o := range obs {
		if kind := observationKind(p, o.ObservedOn, today); kind != "" {
			price := o.Price
			price.Kind = kind
			out[id] = price
		}
	}
	return out, cur, nil
}

// PriceInput is a price observation.
type PriceInput struct {
	Minor      int64
	Amount     string
	Unit       quantity.Unit
	Store      string
	ObservedOn string // ISO date; empty means today
	Source     string // e.g. "receipt"; optional
}

func validAmountUnit(amount string, unit quantity.Unit) (*big.Rat, error) {
	a, err := quantity.ParseAmount(amount)
	if err != nil || a.Sign() <= 0 {
		return nil, invalid("/amount", "must be a positive number such as 500 or 1.5")
	}
	if !slices.Contains(estimate.PriceUnits, unit) {
		return nil, invalid("/unit", "must be g, kg, ml, l, piece, can, pack or bunch")
	}
	return a, nil
}

func validLine(field, v string, max int) (string, error) {
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > max || strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 }) {
		return "", invalid(field, fmt.Sprintf("must be a single line of at most %d characters", max))
	}
	return v, nil
}

func (s *Service) validPrice(in PriceInput, currency string) (estimate.Price, string, error) {
	var p estimate.Price
	if in.Minor < 0 || in.Minor > maxPriceMinor {
		return p, "", invalid("/priceMinor", "must be between 0 and 10000000")
	}
	a, err := validAmountUnit(in.Amount, in.Unit)
	if err != nil {
		return p, "", err
	}
	store, err := validLine("/store", in.Store, maxStoreLen)
	if err != nil {
		return p, "", err
	}
	source, err := validLine("/source", in.Source, maxSourceLen)
	if err != nil {
		return p, "", err
	}
	day := strings.TrimSpace(in.ObservedOn)
	if day == "" {
		day = s.now().Format(time.DateOnly)
	}
	d, err := time.Parse(time.DateOnly, day)
	if err != nil || day > s.now().AddDate(0, 0, 1).Format(time.DateOnly) || d.Year() < 2000 {
		return p, "", invalid("/observedOn", "must be a date (YYYY-MM-DD), not in the future")
	}
	return estimate.Price{Minor: in.Minor, Currency: currency, Amount: a, Unit: in.Unit, Store: store, ObservedOn: day}, source, nil
}

// priceDetails describes a price for the activity log.
func priceDetails(p estimate.Price) map[string]any {
	return map[string]any{"priceMinor": p.Minor, "currency": p.Currency, "amount": p.Amount.RatString(), "unit": string(p.Unit), "date": p.ObservedOn}
}

// AddPrice records what the household paid for an ingredient, in the
// household's currency. Tokens need prices:write (ADR 0018).
func (s *Service) AddPrice(ctx context.Context, a Actor, householdID, ingredientID string, in PriceInput) (storage.PriceEntry, error) {
	var out storage.PriceEntry
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.catalogWrite(ctx, tx, a, householdID, ScopePricesWrite); err != nil {
			return err
		}
		if _, err := storage.GetIngredient(ctx, tx, householdID, ingredientID); err != nil {
			return err
		}
		profile, _, err := s.pricingContext(ctx, tx, householdID)
		if err != nil {
			return err
		}
		p, source, err := s.validPrice(in, profile.CurrencyCode())
		if err != nil {
			return err
		}
		out = storage.PriceEntry{ID: storage.NewID(), HouseholdID: householdID, IngredientID: ingredientID, Price: p, Source: source,
			EnteredVia: a.enteredVia(), CreatedBy: a.person(), CreatedAt: s.now()}
		if err := storage.InsertPrice(ctx, tx, out); err != nil {
			return err
		}
		if err := storage.InsertAudit(ctx, tx, a.audit(storage.AuditEvent{HouseholdID: householdID, Action: "price.added", TargetType: "ingredient",
			TargetID: ingredientID, Details: map[string]any{"new": priceDetails(p), "via": a.enteredVia()}, CreatedAt: out.CreatedAt})); err != nil {
			return err
		}
		return s.recomputeUpcoming(ctx, tx, householdID, out.CreatedAt)
	})
	return out, err
}

// CurrentPrices returns the newest observation per ingredient in the
// household's currency.
func (s *Service) CurrentPrices(ctx context.Context, a Actor, householdID string) (map[string]storage.PriceEntry, error) {
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return nil, err
	}
	p, _, err := s.pricingContext(ctx, s.db.R, householdID)
	if err != nil {
		return nil, err
	}
	return storage.CurrentPrices(ctx, s.db.R, householdID, p.CurrencyCode())
}

// PriceHistory lists the observations of an ingredient, newest first, in
// every currency.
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
func (s *Service) DeletePrice(ctx context.Context, a Actor, householdID, priceID string) error {
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.catalogWrite(ctx, tx, a, householdID, ScopePricesWrite); err != nil {
			return err
		}
		old, err := storage.GetPrice(ctx, tx, householdID, priceID)
		if err != nil {
			return err
		}
		if err := storage.DeletePrice(ctx, tx, householdID, priceID); err != nil {
			return err
		}
		if err := storage.InsertAudit(ctx, tx, a.audit(storage.AuditEvent{HouseholdID: householdID, Action: "price.removed", TargetType: "ingredient",
			TargetID: old.IngredientID, Details: map[string]any{"old": priceDetails(old.Price), "via": a.enteredVia()}, CreatedAt: s.now()})); err != nil {
			return err
		}
		return s.recomputeUpcoming(ctx, tx, householdID, s.now())
	})
}

// ReferenceInput is a researched or estimated price (ADR 0018).
type ReferenceInput struct {
	Minor     int64
	Amount    string
	Unit      quantity.Unit
	Basis     string // researched or estimated
	Source    string
	SourceRef string
	Region    string
	AsOf      string // ISO date; empty means today
}

// SetReferencePrice sets or replaces the household's reference price of an
// ingredient. Tokens need prices:estimate.
func (s *Service) SetReferencePrice(ctx context.Context, a Actor, householdID, ingredientID string, in ReferenceInput) (storage.ReferencePrice, error) {
	var out storage.ReferencePrice
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.catalogWrite(ctx, tx, a, householdID, ScopePricesEstimate); err != nil {
			return err
		}
		if _, err := storage.GetIngredient(ctx, tx, householdID, ingredientID); err != nil {
			return err
		}
		profile, _, err := s.pricingContext(ctx, tx, householdID)
		if err != nil {
			return err
		}
		p, _, err := s.validPrice(PriceInput{Minor: in.Minor, Amount: in.Amount, Unit: in.Unit, ObservedOn: in.AsOf}, profile.CurrencyCode())
		if err != nil {
			var v *ValidationError
			if errors.As(err, &v) && len(v.Fields) == 1 && v.Fields[0].Field == "/observedOn" {
				return invalid("/asOf", "must be a date (YYYY-MM-DD), not in the future")
			}
			return err
		}
		if in.Basis != ReferenceResearched && in.Basis != ReferenceEstimated {
			return invalid("/basis", "must be researched or estimated")
		}
		source, err := validLine("/source", in.Source, maxSourceLen)
		if err != nil {
			return err
		}
		if source == "" {
			return invalid("/source", "name the source, e.g. a shop's website or \"estimate\"")
		}
		ref, err := validLine("/sourceRef", in.SourceRef, 200)
		if err != nil {
			return err
		}
		region, err := validLine("/region", in.Region, maxStoreLen)
		if err != nil {
			return err
		}
		p.Kind = estimate.PriceReference
		out = storage.ReferencePrice{HouseholdID: householdID, IngredientID: ingredientID, Price: p, Basis: in.Basis, Source: source,
			SourceRef: ref, Region: region, UpdatedBy: a.person(), EnteredVia: a.enteredVia(), UpdatedAt: s.now()}
		details := map[string]any{"new": priceDetails(p), "basis": in.Basis, "via": a.enteredVia()}
		if old, err := storage.GetReferencePrice(ctx, tx, householdID, ingredientID); err == nil {
			details["old"] = priceDetails(old.Price)
		} else if !errors.Is(err, storage.ErrNotFound) {
			return err
		}
		if err := storage.UpsertReferencePrice(ctx, tx, out); err != nil {
			return err
		}
		if err := storage.InsertAudit(ctx, tx, a.audit(storage.AuditEvent{HouseholdID: householdID, Action: "reference_price.set",
			TargetType: "ingredient", TargetID: ingredientID, Details: details, CreatedAt: out.UpdatedAt})); err != nil {
			return err
		}
		return s.recomputeUpcoming(ctx, tx, householdID, out.UpdatedAt)
	})
	return out, err
}

// DeleteReferencePrice removes the household's reference price.
func (s *Service) DeleteReferencePrice(ctx context.Context, a Actor, householdID, ingredientID string) error {
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.catalogWrite(ctx, tx, a, householdID, ScopePricesEstimate); err != nil {
			return err
		}
		old, err := storage.GetReferencePrice(ctx, tx, householdID, ingredientID)
		if err != nil {
			return err
		}
		if err := storage.DeleteReferencePrice(ctx, tx, householdID, ingredientID); err != nil {
			return err
		}
		if err := storage.InsertAudit(ctx, tx, a.audit(storage.AuditEvent{HouseholdID: householdID, Action: "reference_price.removed",
			TargetType: "ingredient", TargetID: ingredientID, Details: map[string]any{"old": priceDetails(old.Price), "via": a.enteredVia()},
			CreatedAt: s.now()})); err != nil {
			return err
		}
		return s.recomputeUpcoming(ctx, tx, householdID, s.now())
	})
}

// NutritionInput is per-100-g data; nil values are unknown.
type NutritionInput struct {
	Per100g   map[string]*float64
	Basis     string // official, manufacturer or estimated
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
	if sf, ok := out.Per100g["saturatedFat"]; ok {
		if fat, ok := out.Per100g["fat"]; ok && sf > fat {
			return out, invalid(field+"/per100g/saturatedFat", "must not exceed fat")
		}
	}
	out.Source, out.SourceRef, out.AsOf = strings.TrimSpace(in.Source), strings.TrimSpace(in.SourceRef), strings.TrimSpace(in.AsOf)
	if n := utf8.RuneCountInString(out.Source); n < 1 || n > maxSourceLen || strings.ContainsAny(out.Source, "\n\r\t") {
		return out, invalid(field+"/source", "name the source in at most 80 characters, e.g. a package label")
	}
	if utf8.RuneCountInString(out.SourceRef) > 200 || strings.ContainsAny(out.SourceRef, "\n\r\t") {
		return out, invalid(field+"/sourceRef", "must be a single line of at most 200 characters")
	}
	out.Basis = in.Basis
	if !slices.Contains(estimate.Bases, out.Basis) {
		return out, invalid(field+"/basis", "must be official, manufacturer or estimated")
	}
	if out.Basis != estimate.BasisEstimated && out.SourceRef == "" {
		return out, invalid(field+"/sourceRef", "official and manufacturer values need a checkable reference, e.g. a database ID or product")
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

func nutritionDetails(n estimate.Nutrition) map[string]any {
	return map[string]any{"per100g": n.Per100g, "basis": n.Basis, "source": n.Source, "sourceRef": n.SourceRef}
}

// SetNutrition stores the household's own values for an ingredient; they
// take precedence over instance-wide data. Tokens need nutrition:write.
func (s *Service) SetNutrition(ctx context.Context, a Actor, householdID, ingredientID string, in NutritionInput) (storage.NutritionEntry, error) {
	var out storage.NutritionEntry
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.catalogWrite(ctx, tx, a, householdID, ScopeNutritionWrite); err != nil {
			return err
		}
		if _, err := storage.GetIngredient(ctx, tx, householdID, ingredientID); err != nil {
			return err
		}
		n, err := validNutrition(in, "")
		if err != nil {
			return err
		}
		n.Household, n.EnteredVia = true, a.enteredVia()
		details := map[string]any{"new": nutritionDetails(n), "via": a.enteredVia()}
		if old, err := storage.HouseholdNutrition(ctx, tx, householdID, ingredientID); err == nil {
			details["old"] = nutritionDetails(old.Nutrition)
		} else if !errors.Is(err, storage.ErrNotFound) {
			return err
		}
		out = storage.NutritionEntry{HouseholdID: householdID, IngredientID: ingredientID, Nutrition: n, UpdatedBy: a.person(), UpdatedAt: s.now()}
		if err := storage.UpsertNutrition(ctx, tx, out); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, a.audit(storage.AuditEvent{HouseholdID: householdID, Action: "nutrition.set", TargetType: "ingredient",
			TargetID: ingredientID, Details: details, CreatedAt: out.UpdatedAt}))
	})
	return out, err
}

// DeleteNutrition removes the household's own values; instance-wide data
// applies again.
func (s *Service) DeleteNutrition(ctx context.Context, a Actor, householdID, ingredientID string) error {
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.catalogWrite(ctx, tx, a, householdID, ScopeNutritionWrite); err != nil {
			return err
		}
		old, err := storage.HouseholdNutrition(ctx, tx, householdID, ingredientID)
		if err != nil {
			return err
		}
		if err := storage.DeleteNutrition(ctx, tx, householdID, ingredientID); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, a.audit(storage.AuditEvent{HouseholdID: householdID, Action: "nutrition.removed",
			TargetType: "ingredient", TargetID: ingredientID, Details: map[string]any{"old": nutritionDetails(old.Nutrition), "via": a.enteredVia()},
			CreatedAt: s.now()}))
	})
}

// Nutrition returns the effective data per ingredient.
func (s *Service) Nutrition(ctx context.Context, a Actor, householdID string) (map[string]storage.NutritionEntry, error) {
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return nil, err
	}
	return storage.EffectiveNutrition(ctx, s.db.R, householdID)
}

// NutritionRow is one line of an operator import or the bundled data.
// Basis, Source and AsOf override the values of the whole import.
type NutritionRow struct {
	IngredientID string
	SourceRef    string
	Basis        string
	Source       string
	AsOf         string
	Per100g      map[string]*float64
}

// ImportNutritionAsOperator replaces instance-wide data for the given
// built-in ingredients in one transaction, including bundled data.
func (s *Service) ImportNutritionAsOperator(ctx context.Context, source, asOf, basis string, rows []NutritionRow) (int, error) {
	now := s.now()
	if basis == "" {
		basis = estimate.BasisOfficial
	}
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		for i, r := range rows {
			ing, err := storage.GetIngredient(ctx, tx, "", r.IngredientID)
			if err != nil || !ing.Builtin() {
				return invalid(fmt.Sprintf("row %d", i+1), fmt.Sprintf("unknown built-in ingredient %q", r.IngredientID))
			}
			rowBasis, rowSource, rowAsOf := cmp.Or(r.Basis, basis), cmp.Or(r.Source, source), cmp.Or(r.AsOf, asOf)
			ref := r.SourceRef
			if ref == "" && rowBasis != estimate.BasisEstimated {
				ref = rowSource // the import as a whole is the reference
			}
			n, err := validNutrition(NutritionInput{Per100g: r.Per100g, Basis: rowBasis, Source: rowSource, SourceRef: ref, AsOf: rowAsOf},
				fmt.Sprintf("row %d", i+1))
			if err != nil {
				return err
			}
			n.EnteredVia = "operator"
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
	Currency  string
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
	prices, cur, err := s.resolvedPrices(ctx, s.db.R, householdID)
	if err != nil {
		return out, err
	}
	data, err := nutritionData(ctx, s.db.R, householdID)
	if err != nil {
		return out, err
	}
	out.Servings, out.Currency = view.Content.Servings, cur
	out.Cost = estimate.RecipeCost(view.Content, lookup, prices)
	out.Nutrition = estimate.RecipeNutrition(view.Content, lookup, data)
	return out, nil
}

// IngredientData is what a household knows about an ingredient's
// nutrition and price (ADR 0018).
type IngredientData struct {
	Ingredient  catalog.Ingredient
	Nutrition   *storage.NutritionEntry
	Observation *storage.PriceEntry     // newest in the household's currency
	Reference   *storage.ReferencePrice // in the household's currency
	PriceStatus string                  // current, outdated, reference or unknown
	History     []storage.PriceEntry    // single ingredient only
}

// Filters of IngredientDataList.
const (
	MissingNutrition   = "nutrition"
	MissingPrice       = "price"
	MissingObservation = "observation"
	MissingReference   = "reference"
)

func (d IngredientData) lacks(missing string) bool {
	switch missing {
	case MissingNutrition:
		if d.Nutrition == nil {
			return true
		}
		for _, k := range estimate.Nutrients {
			if _, ok := d.Nutrition.Per100g[k]; !ok {
				return true
			}
		}
		return false
	case MissingPrice:
		return d.PriceStatus == "unknown"
	case MissingObservation:
		return d.PriceStatus != estimate.PriceCurrent
	case MissingReference:
		return d.Reference == nil
	}
	return true
}

// ingredientData loads the data of the given ingredients.
func (s *Service) ingredientData(ctx context.Context, q storage.Querier, householdID string, ings []catalog.Ingredient) ([]IngredientData, error) {
	profile, today, err := s.pricingContext(ctx, q, householdID)
	if err != nil {
		return nil, err
	}
	cur := profile.CurrencyCode()
	nutrition, err := storage.EffectiveNutrition(ctx, q, householdID)
	if err != nil {
		return nil, err
	}
	obs, err := storage.CurrentPrices(ctx, q, householdID, cur)
	if err != nil {
		return nil, err
	}
	refs, err := storage.ReferencePrices(ctx, q, householdID, cur)
	if err != nil {
		return nil, err
	}
	out := make([]IngredientData, 0, len(ings))
	for _, ing := range ings {
		d := IngredientData{Ingredient: ing, PriceStatus: "unknown"}
		if n, ok := nutrition[ing.ID]; ok {
			d.Nutrition = &n
		}
		if r, ok := refs[ing.ID]; ok {
			d.Reference = &r
			d.PriceStatus = estimate.PriceReference
		}
		if o, ok := obs[ing.ID]; ok {
			d.Observation = &o
			if kind := observationKind(profile, o.ObservedOn, today); kind != "" {
				d.PriceStatus = kind
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// IngredientDataList lists ingredients by ID with their data, optionally
// only those with a gap (missing), after cursor (an ingredient ID).
func (s *Service) IngredientDataList(ctx context.Context, a Actor, householdID, missing, cursor string, limit int) ([]IngredientData, string, error) {
	if missing != "" && !slices.Contains([]string{MissingNutrition, MissingPrice, MissingObservation, MissingReference}, missing) {
		return nil, "", invalid("/missing", "must be nutrition, price, observation or reference")
	}
	if limit < 1 || limit > 100 {
		limit = 50
	}
	ings, err := s.Ingredients(ctx, a, householdID)
	if err != nil {
		return nil, "", err
	}
	slices.SortFunc(ings, func(x, y catalog.Ingredient) int { return strings.Compare(x.ID, y.ID) })
	all, err := s.ingredientData(ctx, s.db.R, householdID, ings)
	if err != nil {
		return nil, "", err
	}
	var out []IngredientData
	for _, d := range all {
		if d.Ingredient.ID <= cursor || (missing != "" && !d.lacks(missing)) {
			continue
		}
		if len(out) == limit {
			return out, out[len(out)-1].Ingredient.ID, nil
		}
		out = append(out, d)
	}
	return out, "", nil
}

// OneIngredientData returns the data of one ingredient with its recent
// observations.
func (s *Service) OneIngredientData(ctx context.Context, a Actor, householdID, ingredientID string) (IngredientData, error) {
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return IngredientData{}, err
	}
	ing, err := storage.GetIngredient(ctx, s.db.R, householdID, ingredientID)
	if err != nil {
		return IngredientData{}, err
	}
	list, err := s.ingredientData(ctx, s.db.R, householdID, []catalog.Ingredient{ing})
	if err != nil {
		return IngredientData{}, err
	}
	d := list[0]
	hist, err := storage.PriceHistory(ctx, s.db.R, householdID, ingredientID)
	if err != nil {
		return d, err
	}
	if len(hist) > 20 {
		hist = hist[:20]
	}
	d.History = hist
	return d, nil
}
