// SPDX-License-Identifier: MPL-2.0

// Package estimate computes the cost and the nutrition of a recipe from
// household prices and per-100-g nutrition data. Everything it returns is
// an estimate. A value it cannot compute is nil, never 0, and the lines
// responsible are listed, so "unknown" never looks like "free" or "no
// calories".
package estimate

import (
	"fmt"
	"math"
	"math/big"
	"slices"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
)

// Price is a price for Amount Unit in the smallest unit of Currency (e.g.
// 129 cents for 500 g): an observation of what the household paid, or its
// reference price (ADR 0018).
type Price struct {
	Minor      int64
	Currency   string
	Amount     *big.Rat
	Unit       quantity.Unit
	Store      string
	ObservedOn string // ISO date (observations) or date of the data (reference prices)
	Kind       string // PriceCurrent, PriceOutdated or PriceReference; set when resolved for a calculation
}

// Where a price used in a calculation comes from (ADR 0018).
const (
	PriceCurrent   = "current"   // observation within the household's current limit
	PriceOutdated  = "outdated"  // older observation, still used and marked
	PriceReference = "reference" // the household's reference price
)

// PriceKinds lists the kinds in display order.
var PriceKinds = []string{PriceCurrent, PriceOutdated, PriceReference}

// PriceUnits are the units a price may be given in.
var PriceUnits = []quantity.Unit{quantity.Gram, quantity.Kilogram, quantity.Milliliter, quantity.Liter,
	quantity.Piece, quantity.Can, quantity.Pack, quantity.Bunch}

// Nutrients, per 100 g. Energy in kJ is derived from kcal, not stored.
var Nutrients = []string{"kcal", "protein", "fat", "saturatedFat", "carbs", "sugar", "fiber", "salt"}

// Bases of nutrition data (ADR 0018).
const (
	BasisOfficial     = "official"     // a food composition database
	BasisManufacturer = "manufacturer" // the label of a specific product
	BasisEstimated    = "estimated"    // an average without a checkable source
)

// Bases lists the bases of nutrition data.
var Bases = []string{BasisOfficial, BasisManufacturer, BasisEstimated}

// Nutrition holds per-100-g values; a missing nutrient is absent.
type Nutrition struct {
	Per100g    map[string]float64
	Source     string
	SourceRef  string
	AsOf       string
	Basis      string // official, manufacturer or estimated
	EnteredVia string // AI app or service account that entered it; "operator" for the import; empty for a member
	Household  bool   // the household's own values, not instance data
}

// Missing explains why a line is not part of a total.
type Missing struct {
	Field  string // JSON pointer, e.g. /ingredients/2
	Reason string // unmapped, no_price, no_nutrition, not_convertible
}

// Cost is the estimated cost of a recipe, in the smallest currency unit.
type Cost struct {
	TotalMinor      *int64 // nil if any purchased line has no usable price
	PerServingMinor *int64
	KnownMinor      int64 // sum of the lines that have a price
	Missing         []Missing
	OldestPrice     string           // ISO date of the oldest observation used
	Lines           int              // lines that count towards the cost
	Priced          int              // of those, lines with a usable price
	ByKind          map[string]int64 // KnownMinor split by price kind
}

// NutritionResult is the estimated nutrition of one serving.
type NutritionResult struct {
	PerServing map[string]*float64 // nil per nutrient if any line lacks it
	Missing    []Missing
	Sources    []string
	Lines      int            // lines that count towards nutrition
	Covered    map[string]int // per nutrient, lines with a value
}

// counts reports whether a line is part of the estimates: optional
// lines, seasoning "to taste" or by the pinch and things that are never
// bought (tap water) are left out.
func counts(l recipe.Line, ing catalog.Ingredient, mapped bool) bool {
	if l.Optional || l.Unit == quantity.ToTaste || l.Unit == quantity.Pinch {
		return false
	}
	return !mapped || ing.Purchased
}

func lineQuantity(l recipe.Line) (quantity.Quantity, bool) {
	a, err := quantity.UnmarshalAmount(l.Amount)
	if err != nil || a == nil {
		return quantity.Quantity{}, false
	}
	return quantity.Quantity{Amount: a, Unit: l.Unit}, true
}

// ratio returns q / p, comparing in a shared base unit or via mass.
func ratio(q, p quantity.Quantity, facts quantity.Facts) (*big.Rat, bool) {
	qb, pb := q.Base(), p.Base()
	if qb.Unit == pb.Unit && pb.Amount.Sign() > 0 {
		return new(big.Rat).Quo(qb.Amount, pb.Amount), true
	}
	qm, err1 := q.ToMass(facts)
	pm, err2 := p.ToMass(facts)
	if err1 != nil || err2 != nil || pm.Amount.Sign() <= 0 {
		return nil, false
	}
	return new(big.Rat).Quo(qm.Amount, pm.Amount), true
}

func roundMinor(r *big.Rat) int64 {
	f, _ := r.Float64()
	return int64(math.Round(f))
}

// RecipeCost estimates the cost of c with prices by ingredient ID.
func RecipeCost(c recipe.Content, lookup recipe.Lookup, prices map[string]Price) Cost {
	out := Cost{ByKind: map[string]int64{}}
	total := new(big.Rat)
	byKind := map[string]*big.Rat{}
	for n, l := range c.Ingredients {
		field := fmt.Sprintf("/ingredients/%d", n)
		ing, mapped := catalog.Ingredient{}, false
		if l.IngredientID != "" {
			ing, mapped = lookup(l.IngredientID)
		}
		if !counts(l, ing, mapped) {
			continue
		}
		out.Lines++
		if !mapped {
			out.Missing = append(out.Missing, Missing{field, "unmapped"})
			continue
		}
		p, ok := prices[l.IngredientID]
		if !ok {
			out.Missing = append(out.Missing, Missing{field, "no_price"})
			continue
		}
		q, ok := lineQuantity(l)
		r, ok2 := ratio(q, quantity.Quantity{Amount: p.Amount, Unit: p.Unit}, ing.Facts())
		if !ok || !ok2 {
			out.Missing = append(out.Missing, Missing{field, "not_convertible"})
			continue
		}
		line := r.Mul(r, big.NewRat(p.Minor, 1))
		total.Add(total, line)
		kind := p.Kind
		if kind == "" {
			kind = PriceCurrent
		}
		if byKind[kind] == nil {
			byKind[kind] = new(big.Rat)
		}
		byKind[kind].Add(byKind[kind], line)
		out.Priced++
		if kind != PriceReference && (out.OldestPrice == "" || p.ObservedOn < out.OldestPrice) {
			out.OldestPrice = p.ObservedOn
		}
	}
	out.KnownMinor = roundMinor(total)
	for k, v := range byKind {
		out.ByKind[k] = roundMinor(v)
	}
	if len(out.Missing) == 0 {
		t := out.KnownMinor
		ps := roundMinor(new(big.Rat).Quo(total, big.NewRat(int64(c.Servings), 1)))
		out.TotalMinor, out.PerServingMinor = &t, &ps
	}
	return out
}

// RecipeNutrition estimates the nutrition per serving of c.
func RecipeNutrition(c recipe.Content, lookup recipe.Lookup, data map[string]Nutrition) NutritionResult {
	out := NutritionResult{PerServing: map[string]*float64{}, Covered: map[string]int{}}
	sums := map[string]float64{}
	unknown := map[string]bool{}
	sources := map[string]bool{}
	for n, l := range c.Ingredients {
		field := fmt.Sprintf("/ingredients/%d", n)
		ing, mapped := catalog.Ingredient{}, false
		if l.IngredientID != "" {
			ing, mapped = lookup(l.IngredientID)
		}
		if !counts(l, ing, mapped) {
			continue
		}
		out.Lines++
		fail := func(reason string) {
			out.Missing = append(out.Missing, Missing{field, reason})
			for _, k := range Nutrients {
				unknown[k] = true
			}
		}
		if !mapped {
			fail("unmapped")
			continue
		}
		nd, ok := data[l.IngredientID]
		if !ok {
			fail("no_nutrition")
			continue
		}
		q, ok := lineQuantity(l)
		if !ok {
			fail("not_convertible")
			continue
		}
		m, err := q.ToMass(ing.Facts())
		if err != nil {
			fail("not_convertible")
			continue
		}
		grams, _ := m.Amount.Float64()
		sources[nd.Source] = true
		for _, k := range Nutrients {
			v, has := nd.Per100g[k]
			if !has {
				unknown[k] = true
				continue
			}
			out.Covered[k]++
			sums[k] += v * grams / 100
		}
	}
	for _, k := range Nutrients {
		if unknown[k] {
			out.PerServing[k] = nil
			continue
		}
		v := math.Round(sums[k]/float64(c.Servings)*10) / 10
		out.PerServing[k] = &v
	}
	for s := range sources {
		out.Sources = append(out.Sources, s)
	}
	slices.Sort(out.Sources)
	return out
}

// GramsByGroup sums the grams per serving of c by the group each mapped
// ingredient belongs to (group returns "" for none). Lines that cannot be
// converted to mass are left out: the result is a lower bound.
func GramsByGroup(c recipe.Content, lookup recipe.Lookup, group func(ingredientID string) string) map[string]float64 {
	out := map[string]float64{}
	if c.Servings <= 0 {
		return out
	}
	for _, l := range c.Ingredients {
		g := ""
		if l.IngredientID != "" {
			g = group(l.IngredientID)
		}
		if g == "" {
			continue
		}
		ing, mapped := lookup(l.IngredientID)
		if !mapped || !counts(l, ing, mapped) {
			continue
		}
		q, ok := lineQuantity(l)
		if !ok {
			continue
		}
		m, err := q.ToMass(ing.Facts())
		if err != nil {
			continue
		}
		grams, _ := m.Amount.Float64()
		out[g] += grams / float64(c.Servings)
	}
	return out
}
