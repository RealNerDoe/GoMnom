// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/service"
)

// setProfile changes the household profile through the API.
func setProfile(t *testing.T, c *client, hh string, change func(p *HouseholdProfile)) *httptest.ResponseRecorder {
	t.Helper()
	path := "/api/v1/households/" + hh
	rr := c.do("GET", path, nil, nil)
	h := decodeJSON[Household](t, rr)
	change(&h.Profile)
	return c.do("PATCH", path, map[string]any{"profile": h.Profile}, map[string]string{"If-Match": rr.Header().Get("ETag")})
}

func dalRecipe(t *testing.T, c *client, hh string) Recipe {
	t.Helper()
	body := dalBody("Dal")
	body["content"].(map[string]any)["ingredients"] = []map[string]any{
		{"ingredientId": "red_lentils", "amount": "250", "unit": "g"},
		{"ingredientId": "coconut_milk", "amount": "1", "unit": "can"},
		{"ingredientId": "onion", "amount": "200", "unit": "g"},
	}
	return decodeJSON[Recipe](t, c.do("POST", "/api/v1/households/"+hh+"/recipes", body, nil))
}

// ADR 0018: current and outdated observations, then reference prices,
// coverage and the split by origin.
func TestPriceAgeReferenceAndCoverage(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	hh := "/api/v1/households/" + h.ID
	r := dalRecipe(t, c, h.ID)

	c.do("POST", hh+"/ingredients/red_lentils/prices", map[string]any{"priceMinor": 200, "amount": "500", "unit": "g", "observedOn": daysAgo(10)}, nil)
	c.do("POST", hh+"/ingredients/coconut_milk/prices", map[string]any{"priceMinor": 129, "amount": "1", "unit": "can", "observedOn": daysAgo(200)}, nil)
	// Too old to be used: the reference price applies instead.
	c.do("POST", hh+"/ingredients/onion/prices", map[string]any{"priceMinor": 999, "amount": "1", "unit": "kg", "observedOn": daysAgo(400)}, nil)

	est := decodeJSON[RecipeEstimate](t, c.do("GET", hh+"/recipes/"+r.Id+"/estimate", nil, nil))
	if est.Cost.TotalMinor != nil || est.Cost.Lines != 3 || est.Cost.Priced != 2 || est.Cost.ByKind.Current != 100 || est.Cost.ByKind.Outdated != 129 {
		t.Fatalf("before reference: %+v", est.Cost)
	}
	rr := c.do("PUT", hh+"/ingredients/onion/reference-price", map[string]any{"priceMinor": 150, "amount": "1", "unit": "kg",
		"basis": "researched", "source": "shop website", "region": "Hamburg"}, nil)
	if rr.Code != 200 || decodeJSON[ReferencePrice](t, rr).Currency != "EUR" {
		t.Fatalf("reference: %d %s", rr.Code, rr.Body)
	}
	est = decodeJSON[RecipeEstimate](t, c.do("GET", hh+"/recipes/"+r.Id+"/estimate", nil, nil))
	if est.Cost.TotalMinor == nil || *est.Cost.TotalMinor != 259 || est.Cost.Priced != 3 || est.Cost.ByKind.Reference != 30 {
		t.Fatalf("with reference: %+v", est.Cost)
	}

	// Per-ingredient status and the gap filters.
	d := decodeJSON[IngredientData](t, c.do("GET", hh+"/ingredients/onion/data", nil, nil))
	if d.PriceStatus != "reference" || d.Reference == nil || d.Observation == nil || d.History == nil || len(*d.History) != 1 {
		t.Fatalf("onion data: %+v", d)
	}
	list := decodeJSON[IngredientDataList](t, c.do("GET", hh+"/ingredient-data?missing=observation&limit=100", nil, nil))
	ids := map[string]string{}
	for _, it := range list.Items {
		ids[it.IngredientId] = string(it.PriceStatus)
	}
	if _, ok := ids["red_lentils"]; ok || ids["coconut_milk"] != "outdated" || ids["onion"] != "reference" || ids["carrot"] != "unknown" {
		t.Fatalf("missing observation: %v", ids)
	}
	page := decodeJSON[IngredientDataList](t, c.do("GET", hh+"/ingredient-data?missing=price&limit=5", nil, nil))
	if len(page.Items) != 5 || page.NextCursor == nil {
		t.Fatalf("paging: %+v", page)
	}
	next := decodeJSON[IngredientDataList](t, c.do("GET", hh+"/ingredient-data?missing=price&limit=5&cursor="+*page.NextCursor, nil, nil))
	if len(next.Items) == 0 || next.Items[0].IngredientId <= page.Items[4].IngredientId {
		t.Fatalf("next page: %+v", next.Items)
	}

	// Stricter limits per household: 200 days is no longer outdated.
	if rr := setProfile(t, c, h.ID, func(p *HouseholdProfile) { v := 150; p.PriceOutdatedDays = &v }); rr.Code != 200 {
		t.Fatalf("limits: %d %s", rr.Code, rr.Body)
	}
	est = decodeJSON[RecipeEstimate](t, c.do("GET", hh+"/recipes/"+r.Id+"/estimate", nil, nil))
	if est.Cost.TotalMinor != nil || est.Cost.Priced != 2 {
		t.Fatalf("after stricter limits: %+v", est.Cost)
	}
	if rr := setProfile(t, c, h.ID, func(p *HouseholdProfile) { a, b := 100, 50; p.PriceCurrentDays, p.PriceOutdatedDays = &a, &b }); rr.Code != 422 {
		t.Fatalf("outdated below current: %d", rr.Code)
	}

	// Activity log keeps old and new reference prices.
	c.do("PUT", hh+"/ingredients/onion/reference-price", map[string]any{"priceMinor": 180, "amount": "1", "unit": "kg", "basis": "estimated", "source": "estimate"}, nil)
	var details string
	_ = e.db.R.QueryRow(`SELECT details FROM audit_events WHERE action = 'reference_price.set' ORDER BY created_at DESC LIMIT 1`).Scan(&details)
	if !strings.Contains(details, `"old"`) || !strings.Contains(details, `"priceMinor":150`) || !strings.Contains(details, `"priceMinor":180`) {
		t.Fatalf("audit: %s", details)
	}
	if rr := c.do("DELETE", hh+"/ingredients/onion/reference-price", nil, nil); rr.Code != 204 {
		t.Fatalf("delete reference: %d", rr.Code)
	}
}

// ADR 0018: the household's currency; amounts in other currencies are not
// converted and not used.
func TestHouseholdCurrency(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	hh := "/api/v1/households/" + h.ID
	r := dalRecipe(t, c, h.ID)
	c.do("POST", hh+"/ingredients/red_lentils/prices", map[string]any{"priceMinor": 200, "amount": "500", "unit": "g"}, nil)

	if rr := setProfile(t, c, h.ID, func(p *HouseholdProfile) { x := "XYZ"; p.Currency = &x }); rr.Code != 422 {
		t.Fatalf("unknown currency: %d", rr.Code)
	}
	if rr := setProfile(t, c, h.ID, func(p *HouseholdProfile) { x := "CHF"; p.Currency = &x }); rr.Code != 200 {
		t.Fatalf("CHF: %d %s", rr.Code, rr.Body)
	}
	est := decodeJSON[RecipeEstimate](t, c.do("GET", hh+"/recipes/"+r.Id+"/estimate", nil, nil))
	if est.Currency != "CHF" || est.Cost.Priced != 0 {
		t.Fatalf("EUR prices must not count in CHF: %+v %s", est.Cost, est.Currency)
	}
	p := decodeJSON[Price](t, c.do("POST", hh+"/ingredients/red_lentils/prices", map[string]any{"priceMinor": 250, "amount": "500", "unit": "g"}, nil))
	if p.Currency != "CHF" {
		t.Fatalf("new price currency: %s", p.Currency)
	}
	if hist := decodeJSON[PriceList](t, c.do("GET", hh+"/ingredients/red_lentils/prices", nil, nil)).Items; len(hist) != 2 {
		t.Fatalf("history keeps both currencies: %+v", hist)
	}
	if !household.ValidCurrency("JPY") || household.CurrencyDecimals("JPY") != 0 || household.CurrencyDecimals("EUR") != 2 {
		t.Fatal("currency table")
	}
}

// ADR 0018: basis of nutrition values, saturated fat and the author.
func TestNutritionBasis(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	path := "/api/v1/households/" + h.ID + "/ingredients/onion/nutrition"
	for name, body := range map[string]map[string]any{
		"no basis":         {"per100g": map[string]any{"kcal": 40}, "source": "x"},
		"official no ref":  {"per100g": map[string]any{"kcal": 40}, "basis": "official", "source": "USDA"},
		"sat. fat > fat":   {"per100g": map[string]any{"fat": 1, "saturatedFat": 2}, "basis": "estimated", "source": "x"},
		"unknown basis":    {"per100g": map[string]any{"kcal": 40}, "basis": "guess", "source": "x"},
		"no source at all": {"per100g": map[string]any{"kcal": 40}, "basis": "estimated", "source": ""},
	} {
		if rr := c.do("PUT", path, body, nil); rr.Code != 422 && rr.Code != 400 {
			t.Errorf("%s: %d %s", name, rr.Code, rr.Body)
		}
	}
	rr := c.do("PUT", path, map[string]any{"per100g": map[string]any{"kcal": 40, "fat": 0.1, "saturatedFat": 0.04}, "basis": "official",
		"source": "USDA FoodData Central", "sourceRef": "FDC 170000"}, nil)
	n := decodeJSON[NutritionData](t, rr)
	if rr.Code != 200 || n.Basis != "official" || n.EnteredVia != "" || n.Per100g.SaturatedFat == nil || *n.Per100g.SaturatedFat != 0.04 {
		t.Fatalf("set: %d %s", rr.Code, rr.Body)
	}
	// The operator import is official and entered by the operator.
	v := 350.0
	if _, err := e.svc.ImportNutritionAsOperator(context.Background(), "USDA FoodData Central", "2026-04", "", []service.NutritionRow{
		{IngredientID: "red_lentils", Per100g: map[string]*float64{"kcal": &v}}}); err != nil {
		t.Fatal(err)
	}
	d := decodeJSON[IngredientData](t, c.do("GET", "/api/v1/households/"+h.ID+"/ingredients/red_lentils/data", nil, nil))
	if d.Nutrition == nil || d.Nutrition.Basis != "official" || d.Nutrition.EnteredVia != "operator" || d.Nutrition.Household {
		t.Fatalf("operator data: %+v", d.Nutrition)
	}
}

// ADR 0018: write scopes for AI apps, the author name and the daily limit.
func TestCatalogWriteScopes(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	hh := "/api/v1/households/" + h.ID
	token := func(name string, scopes ...string) *client {
		_, acc := createServiceAccount(t, c, h.ID, map[string]any{"name": name, "scopes": scopes})
		return e.bearer(acc.Token)
	}
	reader := token("Leser", "recipes:read")
	nutri := token("Nährwerte", "nutrition:write")
	prices := token("Kassenbon", "prices:write")
	estimates := token("Preisschätzer", "prices:estimate")

	nutrition := map[string]any{"per100g": map[string]any{"kcal": 40}, "basis": "estimated", "source": "KI-Schätzung"}
	observation := map[string]any{"priceMinor": 129, "amount": "1", "unit": "kg", "source": "receipt"}
	reference := map[string]any{"priceMinor": 150, "amount": "1", "unit": "kg", "basis": "estimated", "source": "estimate"}
	for _, tc := range []struct {
		who          *client
		method, path string
		body         map[string]any
		want         int
	}{
		{reader, "PUT", "/ingredients/onion/nutrition", nutrition, 403},
		{reader, "POST", "/ingredients/onion/prices", observation, 403},
		{reader, "PUT", "/ingredients/onion/reference-price", reference, 403},
		{nutri, "PUT", "/ingredients/onion/nutrition", nutrition, 200},
		{nutri, "POST", "/ingredients/onion/prices", observation, 403},
		{prices, "POST", "/ingredients/onion/prices", observation, 201},
		{prices, "PUT", "/ingredients/onion/reference-price", reference, 403},
		{estimates, "PUT", "/ingredients/onion/reference-price", reference, 200},
		{estimates, "POST", "/ingredients/onion/prices", observation, 403},
		{reader, "GET", "/ingredient-data?missing=nutrition", nil, 200},
	} {
		var body any
		if tc.body != nil {
			body = tc.body
		}
		if rr := tc.who.do(tc.method, hh+tc.path, body, nil); rr.Code != tc.want {
			t.Errorf("%s %s: %d, want %d (%s)", tc.method, tc.path, rr.Code, tc.want, rr.Body)
		}
	}
	d := decodeJSON[IngredientData](t, c.do("GET", hh+"/ingredients/onion/data", nil, nil))
	if d.Nutrition == nil || d.Nutrition.EnteredVia != "Nährwerte" || d.Observation == nil || d.Observation.EnteredVia != "Kassenbon" ||
		d.Observation.Source != "receipt" || d.Reference == nil || d.Reference.EnteredVia != "Preisschätzer" {
		t.Fatalf("authors: %+v", d)
	}

	// At most 500 writes per day and token.
	last := 0
	for i := range service.CatalogWritesPerDay + 1 {
		ref := map[string]any{"priceMinor": 100 + i, "amount": "1", "unit": "kg", "basis": "estimated", "source": "estimate"}
		last = estimates.do("PUT", hh+"/ingredients/carrot/reference-price", ref, nil).Code
		if last == 429 {
			if i < service.CatalogWritesPerDay-1 {
				t.Fatalf("limited after %d writes", i)
			}
			break
		}
	}
	if last != 429 {
		t.Fatalf("no daily limit: %d", last)
	}
	// Members are not limited.
	if rr := c.do("PUT", hh+"/ingredients/carrot/reference-price", reference, nil); rr.Code != 200 {
		t.Fatalf("member after the token's limit: %d", rr.Code)
	}
}

// A price noted while shopping offline is sent again after a lost
// response: the same Idempotency-Key records it once.
func TestPriceRetryWithIdempotencyKey(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	hh := "/api/v1/households/" + h.ID
	body := map[string]any{"priceMinor": 249, "amount": "500", "unit": "g", "store": "Markt", "source": "Einkaufsliste"}
	key := map[string]string{"Idempotency-Key": "price-abc"}
	first := decodeJSON[Price](t, c.do("POST", hh+"/ingredients/red_lentils/prices", body, key))
	again := decodeJSON[Price](t, c.do("POST", hh+"/ingredients/red_lentils/prices", body, key))
	if first.Id != again.Id {
		t.Fatalf("retry recorded a second price: %s, %s", first.Id, again.Id)
	}
	if hist := decodeJSON[PriceList](t, c.do("GET", hh+"/ingredients/red_lentils/prices", nil, nil)).Items; len(hist) != 1 || hist[0].Store != "Markt" {
		t.Fatalf("history: %+v", hist)
	}
}
