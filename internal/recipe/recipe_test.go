// SPDX-License-Identifier: MPL-2.0

package recipe

import (
	"errors"
	"strings"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
)

func lookup(t *testing.T) Lookup {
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

func intp(v int) *int { return &v }

func dal() Content {
	return Content{
		Title: "  Rote-Linsen-Dal ", Servings: 4, ActiveMinutes: 15, TotalMinutes: 35, Tags: []string{"Indisch", "schnell", "indisch"},
		Ingredients: []Line{
			{IngredientID: "red_lentils", Amount: "250", Unit: quantity.Gram},
			{IngredientID: "onion", Name: "Zwiebel", Amount: "1", Unit: quantity.Piece, Note: "gewürfelt"},
			{IngredientID: "coconut_milk", Amount: "1", Unit: quantity.Can},
			{IngredientID: "garam_masala", Amount: "1,5", Unit: quantity.Teaspoon},
			{Name: "Curryblätter", Amount: "½", Unit: quantity.Bunch, Optional: true},
			{IngredientID: "salt", Unit: quantity.ToTaste, Amount: "7"},
		},
		Steps: []Step{
			{Text: "Zwiebel andünsten.", Device: &Setting{Kind: "stove", Mode: "medium", Seconds: 300}},
			{Text: "Alles 20 Minuten köcheln lassen."},
		},
	}
}

func TestValidateNormalizes(t *testing.T) {
	c := dal()
	if err := Validate(&c, lookup(t)); err != nil {
		t.Fatal(err)
	}
	if c.Title != "Rote-Linsen-Dal" || c.Language != "de" || strings.Join(c.Tags, ",") != "indisch,schnell" {
		t.Fatalf("normalized: %+v", c)
	}
	if c.Ingredients[0].Name != "Rote Linsen" || c.Ingredients[3].Amount != "3/2" || c.Ingredients[4].Amount != "1/2" || c.Ingredients[5].Amount != "" {
		t.Fatalf("lines: %+v", c.Ingredients)
	}
	if strings.Join(c.Devices, ",") != "stove" {
		t.Fatalf("step appliances are required devices: %v", c.Devices)
	}
}

func fields(t *testing.T, err error) map[string]bool {
	t.Helper()
	var v household.ValidationError
	if !errors.As(err, &v) {
		t.Fatalf("want validation error, got %v", err)
	}
	out := map[string]bool{}
	for _, f := range v {
		out[f.Field] = true
	}
	return out
}

func TestValidateRejects(t *testing.T) {
	c := Content{Title: "", Servings: 0, ActiveMinutes: 30, TotalMinutes: 10, Language: "fr", ShelfLifeDays: 9, Devices: []string{"spaceship"},
		Ingredients: []Line{{IngredientID: "unicorn", Amount: "1", Unit: quantity.Piece}, {Name: "Mehl", Amount: "-1", Unit: quantity.Gram}, {Name: "x", Unit: "cup"}},
		Steps:       []Step{{Text: " "}}, Source: &Source{URL: "javascript:alert(1)"}}
	got := fields(t, Validate(&c, lookup(t)))
	for _, f := range []string{"/title", "/servings", "/totalMinutes", "/language", "/shelfLifeDays", "/devices", "/ingredients/0/ingredientId",
		"/ingredients/1/amount", "/ingredients/2/unit", "/steps/0/text", "/source/url"} {
		if !got[f] {
			t.Errorf("missing error for %s (got %v)", f, got)
		}
	}
	if got := fields(t, Validate(&Content{Title: "x", Servings: 1}, lookup(t))); !got["/ingredients"] || !got["/steps"] {
		t.Errorf("empty recipe: %v", got)
	}
}

func TestApplianceSafety(t *testing.T) {
	cases := []struct {
		s     Setting
		field string // "" = valid
	}{
		{Setting{Kind: "thermomix", Model: "tm6", TemperatureC: intp(100), Speed: "1", Seconds: 600}, ""},
		{Setting{Kind: "thermomix", TemperatureC: intp(100), Speed: "8", Seconds: 60}, "/speed"},
		{Setting{Kind: "thermomix", TemperatureC: intp(50), Speed: "turbo", Seconds: 2}, "/speed"},
		{Setting{Kind: "thermomix", Speed: "turbo", Seconds: 30}, "/seconds"},
		{Setting{Kind: "thermomix", Speed: "turbo", Seconds: 3}, ""},
		{Setting{Kind: "thermomix", Speed: "10.5"}, "/speed"},
		{Setting{Kind: "thermomix", Model: "tm5", TemperatureC: intp(150), Speed: "spoon"}, "/temperatureC"},
		{Setting{Kind: "thermomix", Model: "tm7", TemperatureC: intp(150), Speed: "spoon", Mode: "high_temperature"}, ""},
		{Setting{Kind: "thermomix", TemperatureC: intp(200)}, "/temperatureC"},
		{Setting{Kind: "thermomix", Mode: "knead", TemperatureC: intp(60)}, "/mode"},
		{Setting{Kind: "oven", TemperatureC: intp(200), Mode: "convection", Seconds: 1800}, ""},
		{Setting{Kind: "oven", TemperatureC: intp(400)}, "/temperatureC"},
		{Setting{Kind: "oven", Speed: "3"}, ""}, // reported on the setting itself
		{Setting{Kind: "microwave", Watts: intp(800), Seconds: 120}, ""},
		{Setting{Kind: "microwave", Seconds: 7200}, "/seconds"},
		{Setting{Kind: "microwave", TemperatureC: intp(100)}, "/temperatureC"},
		{Setting{Kind: "stove", Watts: intp(500)}, "/watts"},
		{Setting{Kind: "toaster"}, "/kind"},
	}
	for n, c := range cases {
		r := dal()
		s := c.s
		r.Steps = []Step{{Text: "Los.", Device: &s}}
		err := Validate(&r, lookup(t))
		if c.s.Kind == "oven" && c.s.Speed != "" {
			if !fields(t, err)["/steps/0/device"] {
				t.Errorf("case %d: thermomix-only fields on an oven accepted", n)
			}
			continue
		}
		if c.field == "" {
			if err != nil {
				t.Errorf("case %d (%+v): %v", n, c.s, err)
			}
			continue
		}
		if err == nil || !fields(t, err)["/steps/0/device"+c.field] {
			t.Errorf("case %d (%+v): want error on %s, got %v", n, c.s, c.field, err)
		}
	}
}

func TestScale(t *testing.T) {
	c := dal()
	if err := Validate(&c, lookup(t)); err != nil {
		t.Fatal(err)
	}
	s, err := c.Scale(6)
	if err != nil {
		t.Fatal(err)
	}
	if s.Servings != 6 || s.Ingredients[0].Amount != "375" || s.Ingredients[3].Amount != "9/4" || s.Ingredients[5].Amount != "" {
		t.Fatalf("scaled: %+v", s.Ingredients)
	}
	if c.Ingredients[0].Amount != "250" {
		t.Fatal("scaling changed the original")
	}
	back, _ := s.Scale(4)
	if back.Ingredients[3].Amount != "3/2" {
		t.Fatalf("round trip drifted: %s", back.Ingredients[3].Amount)
	}
	if _, err := c.Scale(0); err == nil {
		t.Fatal("zero servings accepted")
	}
}

func TestDerive(t *testing.T) {
	l := lookup(t)
	c := dal()
	if err := Validate(&c, l); err != nil {
		t.Fatal(err)
	}
	d := Derive(c, l)
	if d.Diets["vegan"] != Unknown || d.Diets["pescatarian"] != Unknown {
		t.Fatalf("unmapped line must make diets unknown: %v", d.Diets)
	}
	if len(d.Issues) != 1 || d.Issues[0].Field != "/ingredients/4" || d.Issues[0].Code != "unmapped" {
		t.Fatalf("issues: %+v", d.Issues)
	}
	c.Ingredients = c.Ingredients[:4]
	d = Derive(c, l)
	if d.Diets["vegan"] != Yes || d.Diets["gluten_free"] != Yes || len(d.Allergens) != 0 {
		t.Fatalf("mapped dal: %+v", d)
	}
	c.Ingredients = append(c.Ingredients, Line{IngredientID: "butter", Name: "Butter", Amount: "1", Unit: quantity.Tablespoon},
		Line{IngredientID: "onion", Name: "Zwiebel", Amount: "1", Unit: quantity.Teaspoon})
	d = Derive(c, l)
	if d.Diets["vegan"] != No || d.Diets["vegetarian"] != Yes || strings.Join(d.Allergens, ",") != "milk" {
		t.Fatalf("with butter: %+v", d)
	}
	if last := d.Issues[len(d.Issues)-1]; last.Code != "unit_not_convertible" || last.Field != "/ingredients/5" {
		t.Fatalf("teaspoons of onion: %+v", d.Issues)
	}
	if ids := IngredientIDs(c); len(ids) != 5 {
		t.Fatalf("ids: %v", ids)
	}
	if txt := SearchText(c, l); !strings.Contains(txt, "Red lentils") || !strings.Contains(txt, "indisch") {
		t.Fatalf("search text: %s", txt)
	}
}
