// SPDX-License-Identifier: MPL-2.0

package estimate

import (
	"math/big"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
)

func lookup(t *testing.T) recipe.Lookup {
	t.Helper()
	ings, _, err := catalog.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]catalog.Ingredient{}
	for _, i := range ings {
		m[i.ID] = i
	}
	return func(id string) (catalog.Ingredient, bool) { i, ok := m[id]; return i, ok }
}

func dal() recipe.Content {
	return recipe.Content{Servings: 4, Ingredients: []recipe.Line{
		{IngredientID: "red_lentils", Amount: "250", Unit: quantity.Gram},
		{IngredientID: "onion", Amount: "2", Unit: quantity.Piece},
		{IngredientID: "coconut_milk", Amount: "1", Unit: quantity.Can},
		{IngredientID: "olive_oil", Amount: "2", Unit: quantity.Tablespoon},
		{IngredientID: "salt", Unit: quantity.ToTaste},
		{IngredientID: "water", Amount: "500", Unit: quantity.Milliliter},
		{IngredientID: "cilantro", Amount: "1", Unit: quantity.Bunch, Optional: true},
	}}
}

func r(s string) *big.Rat { v, _ := new(big.Rat).SetString(s); return v }

func TestRecipeCost(t *testing.T) {
	prices := map[string]Price{
		"red_lentils":  {Cents: 199, Amount: r("500"), Unit: quantity.Gram, ObservedOn: "2026-11-20"},   // 250 g → 99.5
		"onion":        {Cents: 149, Amount: r("1"), Unit: quantity.Kilogram, ObservedOn: "2026-11-01"}, // 220 g → 32.78
		"coconut_milk": {Cents: 129, Amount: r("1"), Unit: quantity.Can, ObservedOn: "2026-11-25"},      // 129
		"olive_oil":    {Cents: 699, Amount: r("1/2"), Unit: quantity.Liter, ObservedOn: "2026-10-15"},  // 30 ml → 41.94
	}
	c := RecipeCost(dal(), lookup(t), prices)
	if c.TotalCents == nil || *c.TotalCents != 303 || *c.PerServingCents != 76 || c.OldestPrice != "2026-10-15" || len(c.Missing) != 0 {
		t.Fatalf("cost: %+v total=%v", c, deref(c.TotalCents))
	}

	// A missing price makes the total unknown, never smaller.
	delete(prices, "onion")
	c = RecipeCost(dal(), lookup(t), prices)
	if c.TotalCents != nil || c.PerServingCents != nil || c.KnownCents != 270 || len(c.Missing) != 1 || c.Missing[0] != (Missing{"/ingredients/1", "no_price"}) {
		t.Fatalf("missing price: %+v", c)
	}
	// Pieces cannot be priced per kg without a weight per piece; unmapped lines are unknown.
	content := dal()
	content.Ingredients = append(content.Ingredients, recipe.Line{Name: "Curryblätter", Amount: "5", Unit: quantity.Piece},
		recipe.Line{IngredientID: "lettuce", Amount: "1", Unit: quantity.Teaspoon})
	prices["onion"] = Price{Cents: 30, Amount: r("1"), Unit: quantity.Piece, ObservedOn: "2026-11-01"}
	prices["lettuce"] = Price{Cents: 99, Amount: r("1"), Unit: quantity.Piece, ObservedOn: "2026-11-01"}
	c = RecipeCost(content, lookup(t), prices)
	if c.TotalCents != nil || len(c.Missing) != 2 || c.Missing[0].Reason != "unmapped" || c.Missing[1].Reason != "not_convertible" {
		t.Fatalf("unmapped/unconvertible: %+v", c)
	}
}

func deref(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestRecipeNutrition(t *testing.T) {
	data := map[string]Nutrition{
		"red_lentils":  {Per100g: map[string]float64{"kcal": 350, "protein": 24, "fat": 1.5, "carbs": 50, "sugar": 2, "fiber": 11, "salt": 0}, Source: "USDA FDC"},
		"onion":        {Per100g: map[string]float64{"kcal": 40, "protein": 1.1, "fat": 0.1, "carbs": 9, "sugar": 4, "fiber": 1.7, "salt": 0}, Source: "USDA FDC"},
		"coconut_milk": {Per100g: map[string]float64{"kcal": 197, "protein": 2, "fat": 21, "carbs": 3, "sugar": 2, "fiber": 0, "salt": 0.03}, Source: "Packung"},
		"olive_oil":    {Per100g: map[string]float64{"kcal": 884, "protein": 0, "fat": 100, "carbs": 0, "sugar": 0, "fiber": 0}, Source: "USDA FDC"},
	}
	n := RecipeNutrition(dal(), lookup(t), data)
	// 250 g lentils 875 + 220 g onion 88 + 400 g coconut milk 788 + 27.6 g oil 244 kcal, 4 servings.
	if n.PerServing["kcal"] == nil || *n.PerServing["kcal"] < 495 || *n.PerServing["kcal"] > 502 {
		t.Fatalf("kcal: %v", n.PerServing["kcal"])
	}
	// Olive oil has no salt value: salt is unknown, the rest is known.
	if n.PerServing["salt"] != nil || n.PerServing["protein"] == nil {
		t.Fatalf("partial nutrient: %+v", n.PerServing)
	}
	if len(n.Sources) != 2 || len(n.Missing) != 0 {
		t.Fatalf("sources/missing: %+v", n)
	}
	delete(data, "onion")
	n = RecipeNutrition(dal(), lookup(t), data)
	if n.PerServing["kcal"] != nil || len(n.Missing) != 1 || n.Missing[0].Reason != "no_nutrition" {
		t.Fatalf("missing data: %+v", n)
	}
}
