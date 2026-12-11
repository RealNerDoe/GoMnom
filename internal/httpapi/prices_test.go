// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/service"
)

func TestPricesNutritionEstimate(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	hh := "/api/v1/households/" + h.ID

	body := dalBody("Dal")
	content := body["content"].(map[string]any)
	content["ingredients"] = []map[string]any{
		{"ingredientId": "red_lentils", "amount": "250", "unit": "g"},
		{"ingredientId": "coconut_milk", "amount": "1", "unit": "can"},
		{"ingredientId": "salt", "unit": "to_taste"},
	}
	recipe := decodeJSON[Recipe](t, c.do("POST", hh+"/recipes", body, nil))

	// Without prices the cost is unknown, never 0. Nutrition comes from the
	// bundled data (BLS for both); sugar of the lentils and coconut milk is
	// known, so every nutrient is covered.
	rr := c.do("GET", hh+"/recipes/"+recipe.Id+"/estimate", nil, nil)
	est := decodeJSON[RecipeEstimate](t, rr)
	if rr.Code != 200 || est.Cost.TotalMinor != nil || est.Cost.KnownMinor != 0 || len(est.Cost.Missing) != 2 ||
		!strings.Contains(rr.Body.String(), `"totalMinor":null`) {
		t.Fatalf("no prices: %d %s", rr.Code, rr.Body)
	}
	if n := est.Nutrition; n.PerServing.Kcal == nil || n.PerServing.Fiber == nil || n.Covered["sugar"] != 2 || n.Lines != 2 ||
		strings.Join(n.Sources, ",") != "Bundeslebensmittelschlüssel 4.0, Max Rubner-Institut (CC BY 4.0)" {
		t.Fatalf("bundled nutrition: %+v", n)
	}

	if rr := c.do("POST", hh+"/ingredients/red_lentils/prices", map[string]any{"priceMinor": 199, "amount": "500", "unit": "g", "store": "Markt"}, nil); rr.Code != 201 {
		t.Fatalf("price: %d %s", rr.Code, rr.Body)
	}
	c.do("POST", hh+"/ingredients/coconut_milk/prices", map[string]any{"priceMinor": 150, "amount": "1", "unit": "can", "observedOn": daysAgo(40)}, nil)
	rr = c.do("POST", hh+"/ingredients/coconut_milk/prices", map[string]any{"priceMinor": 129, "amount": "1", "unit": "can", "observedOn": daysAgo(20)}, nil)
	newest := decodeJSON[Price](t, rr)
	for _, bad := range []map[string]any{
		{"priceMinor": -1, "amount": "1", "unit": "g"}, {"priceMinor": 1, "amount": "0", "unit": "g"},
		{"priceMinor": 1, "amount": "1", "unit": "tsp"}, {"priceMinor": 1, "amount": "1", "unit": "g", "observedOn": "2999-01-01"},
	} {
		if rr := c.do("POST", hh+"/ingredients/onion/prices", bad, nil); rr.Code != 422 {
			t.Errorf("bad price %v: %d", bad, rr.Code)
		}
	}
	if rr := c.do("POST", hh+"/ingredients/unicorn/prices", map[string]any{"priceMinor": 1, "amount": "1", "unit": "g"}, nil); rr.Code != 404 {
		t.Fatalf("unknown ingredient: %d", rr.Code)
	}
	if items := decodeJSON[PriceList](t, c.do("GET", hh+"/ingredients/coconut_milk/prices", nil, nil)).Items; len(items) != 2 || items[0].PriceMinor != 129 {
		t.Fatalf("history: %+v", items)
	}
	if items := decodeJSON[PriceList](t, c.do("GET", hh+"/prices", nil, nil)).Items; len(items) != 2 {
		t.Fatalf("current: %+v", items)
	}

	est = decodeJSON[RecipeEstimate](t, c.do("GET", hh+"/recipes/"+recipe.Id+"/estimate", nil, nil))
	// 250 g of 1.99/500 g = 99.5 ct + 129 ct; salt to taste is not counted.
	if est.Cost.TotalMinor == nil || *est.Cost.TotalMinor != 229 || *est.Cost.PerServingMinor != 57 || est.Currency != "EUR" {
		t.Fatalf("cost: %+v", est.Cost)
	}
	if est = decodeJSON[RecipeEstimate](t, c.do("GET", hh+"/recipes/"+recipe.Id+"/estimate?servings=8", nil, nil)); *est.Cost.TotalMinor != 457 || est.Servings != 8 {
		t.Fatalf("scaled cost: %+v", est.Cost)
	}
	if rr := c.do("DELETE", hh+"/prices/"+newest.Id, nil, nil); rr.Code != 204 {
		t.Fatalf("delete price: %d", rr.Code)
	}

	// Instance data from the operator, overridden by the household.
	kcal := func(v float64) *float64 { return &v }
	if _, err := e.svc.ImportNutritionAsOperator(context.Background(), "USDA FoodData Central", "2026-04", "official", []service.NutritionRow{
		{IngredientID: "red_lentils", Per100g: map[string]*float64{"kcal": kcal(350), "protein": kcal(24)}},
		{IngredientID: "coconut_milk", Per100g: map[string]*float64{"kcal": kcal(230), "protein": kcal(2)}},
	}); err != nil {
		t.Fatal(err)
	}
	rr = c.do("PUT", hh+"/ingredients/coconut_milk/nutrition", map[string]any{"per100g": map[string]any{"kcal": 197, "protein": 2, "fat": nil}, "basis": "manufacturer", "source": "Packung", "sourceRef": "Kokosmilch 400 ml"}, nil)
	if rr.Code != 200 || !decodeJSON[NutritionData](t, rr).Household {
		t.Fatalf("set nutrition: %d %s", rr.Code, rr.Body)
	}
	if rr := c.do("PUT", hh+"/ingredients/coconut_milk/nutrition", map[string]any{"per100g": map[string]any{"kcal": 2000}, "basis": "estimated", "source": "x"}, nil); rr.Code != 422 {
		t.Fatalf("implausible kcal: %d", rr.Code)
	}
	est = decodeJSON[RecipeEstimate](t, c.do("GET", hh+"/recipes/"+recipe.Id+"/estimate", nil, nil))
	// (250·3.5 + 400·1.97) / 4 = 415.75 kcal; fat is unknown.
	if est.Nutrition.PerServing.Kcal == nil || *est.Nutrition.PerServing.Kcal != 415.8 || est.Nutrition.PerServing.Fat != nil ||
		strings.Join(est.Nutrition.Sources, ",") != "Packung,USDA FoodData Central" {
		t.Fatalf("nutrition: %+v", est.Nutrition)
	}
	if rr := c.do("DELETE", hh+"/ingredients/coconut_milk/nutrition", nil, nil); rr.Code != 204 {
		t.Fatalf("delete nutrition: %d", rr.Code)
	}
	list := decodeJSON[NutritionList](t, c.do("GET", hh+"/nutrition", nil, nil)).Items
	byID := map[string]NutritionData{}
	for _, n := range list {
		byID[n.IngredientId] = n
	}
	if n := byID["coconut_milk"]; n.Household || n.Source != "USDA FoodData Central" || n.EnteredVia != "operator" {
		t.Fatalf("nutrition list: %+v", n)
	}
	if n := byID["onion"]; n.EnteredVia != "bundled" || n.SourceRef != "FDC 170000" || n.Basis != "official" {
		t.Fatalf("bundled onion: %+v", n)
	}

	// Service accounts may read estimates but not record prices.
	_, acc := createServiceAccount(t, c, h.ID, map[string]any{"name": "Agent", "scopes": []string{"recipes:read"}})
	agent := e.bearer(acc.Token)
	if rr := agent.do("GET", hh+"/recipes/"+recipe.Id+"/estimate", nil, nil); rr.Code != 200 {
		t.Fatalf("agent estimate: %d", rr.Code)
	}
	if rr := agent.do("POST", hh+"/ingredients/onion/prices", map[string]any{"priceMinor": 1, "amount": "1", "unit": "g"}, nil); rr.Code != 403 {
		t.Fatalf("agent price: %d", rr.Code)
	}
}

func daysAgo(n int) string { return time.Now().AddDate(0, 0, -n).Format(time.DateOnly) }
