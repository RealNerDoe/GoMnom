// SPDX-License-Identifier: MPL-2.0

package catalog

import (
	"errors"
	"math/big"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
)

func builtin(t *testing.T) []Ingredient {
	t.Helper()
	ings, digest, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if len(ings) < 120 || len(digest) != 64 {
		t.Fatalf("catalog has %d ingredients, digest %q", len(ings), digest)
	}
	return ings
}

func byID(t *testing.T, ings []Ingredient, id string) Ingredient {
	t.Helper()
	for _, i := range ings {
		if i.ID == id {
			return i
		}
	}
	t.Fatalf("no ingredient %s", id)
	return Ingredient{}
}

func TestBuiltinCatalog(t *testing.T) {
	ings := builtin(t)
	// Diet rules are hard rules; spot-check the data that drives them.
	for id, diets := range map[string][]string{
		"chicken_breast": {"vegetarian", "vegan", "pescatarian"},
		"salmon":         {"vegetarian", "vegan"},
		"parmesan":       {"vegetarian", "vegan", "lactose_free"},
		"butter":         {"vegan", "lactose_free"},
		"honey":          {"vegan"},
		"pasta":          {"gluten_free"},
	} {
		ing := byID(t, ings, id)
		for _, d := range diets {
			if ing.SuitableFor([]string{d}) {
				t.Errorf("%s must not be %s", id, d)
			}
		}
	}
	for _, id := range []string{"tofu", "hard_cheese_veg", "red_lentils", "onion"} {
		if !byID(t, ings, id).SuitableFor([]string{"vegetarian"}) {
			t.Errorf("%s is vegetarian", id)
		}
	}
	if !byID(t, ings, "eggs").SuitableFor([]string{"vegetarian"}) || byID(t, ings, "eggs").SuitableFor([]string{"vegan"}) {
		t.Error("eggs: vegetarian but not vegan")
	}
	for _, ing := range ings {
		if !ing.Builtin() || ing.Retired {
			t.Errorf("%s: built-in flags", ing.ID)
		}
	}
}

func TestFactsAndAccepts(t *testing.T) {
	ings := builtin(t)
	tomatoes := byID(t, ings, "canned_tomatoes")
	q, _ := quantity.New("2", quantity.Can)
	if g, err := q.ToMass(tomatoes.Facts()); err != nil || g.Amount.Cmp(big.NewRat(800, 1)) != 0 {
		t.Fatalf("2 cans of tomatoes: %v %v", g, err)
	}
	eggs := byID(t, ings, "eggs")
	q, _ = quantity.New("1", quantity.Pack)
	if g, err := q.ToMass(eggs.Facts()); err != nil || g.Amount.Cmp(big.NewRat(360, 1)) != 0 {
		t.Fatalf("a pack of eggs: %v %v", g, err)
	}
	pepper := byID(t, ings, "bell_pepper")
	powder := byID(t, ings, "paprika_powder")
	if !pepper.Accepts(quantity.Piece) || pepper.Accepts(quantity.Teaspoon) {
		t.Error("bell pepper: pieces yes, teaspoons no")
	}
	if !powder.Accepts(quantity.Teaspoon) || powder.Accepts(quantity.Piece) {
		t.Error("paprika powder: teaspoons yes, pieces no")
	}
	cream := Ingredient{Name: Names{De: "Sahne"}, Dimension: quantity.Volume, Category: "chilled", DensityGPerML: big.NewRat(1, 1), Packages: []Package{
		{Unit: quantity.Pack, Amount: big.NewRat(200, 1), ContentUnit: quantity.Milliliter},
		{Unit: quantity.Pack, Amount: big.NewRat(500, 1), ContentUnit: quantity.Milliliter},
	}}
	if err := Validate(&cream); err != nil {
		t.Fatalf("several sizes per unit: %v", err)
	}
	q, _ = quantity.New("1", quantity.Pack)
	if g, err := q.ToMass(cream.Facts()); err != nil || g.Amount.Cmp(big.NewRat(200, 1)) != 0 {
		t.Fatalf("a pack means the first size: %v %v", g, err)
	}
	cream.Packages = append(cream.Packages, cream.Packages[0])
	if err := Validate(&cream); err == nil {
		t.Fatal("duplicate package size accepted")
	}
	if !powder.Accepts(quantity.Pinch) || !powder.Accepts(quantity.ToTaste) {
		t.Error("pinch and to taste fit everything")
	}
}

func TestMatch(t *testing.T) {
	ings := builtin(t)
	custom := Ingredient{ID: "c1", HouseholdID: "h1", Name: Names{De: "Omas Gewürzmischung"}, Dimension: quantity.Mass, Category: "spices"}
	m := NewMatcher(append(ings, custom))
	cases := []struct {
		text      string
		unit      quantity.Unit
		want      string
		confident bool
	}{
		{"Zwiebel", "", "onion", true},
		{"Zwiebeln", quantity.Piece, "onion", true},
		{"rote Zwiebeln", quantity.Piece, "red_onion", true},
		{"Möhren (in Scheiben)", "", "carrot", true},
		{"Tomaten", "", "tomato", true},
		{"tomatoes", "", "tomato", true},
		{"Paprika", quantity.Piece, "bell_pepper", true},
		{"paprika", quantity.Teaspoon, "paprika_powder", true},
		{"Paprika", "", "", false}, // ambiguous without a unit
		{"frische Petersilie", "", "parsley", false},
		{"Bio-Kichererbsen", quantity.Can, "chickpeas", false},
		{"omas gewürzmischung", quantity.Teaspoon, "c1", true},
		{"Kartof", "", "potato", false},
	}
	for _, c := range cases {
		res := m.Match(c.text, c.unit)
		if c.want == "" {
			if res.Confident {
				t.Errorf("%q: confident %s, want ambiguity", c.text, res.Candidates[0].Ingredient.ID)
			}
			continue
		}
		if len(res.Candidates) == 0 || res.Candidates[0].Ingredient.ID != c.want || res.Confident != c.confident {
			got := ""
			if len(res.Candidates) > 0 {
				got = res.Candidates[0].Ingredient.ID
			}
			t.Errorf("%q (%s): got %s confident=%v, want %s confident=%v", c.text, c.unit, got, res.Confident, c.want, c.confident)
		}
	}
	if res := m.Match("Einhornfleisch", ""); len(res.Candidates) != 0 {
		t.Errorf("unknown ingredient matched %v", res.Candidates[0].Ingredient.ID)
	}
	if res := m.Match("  ", ""); len(res.Candidates) != 0 {
		t.Error("blank text matched")
	}
}

func TestValidate(t *testing.T) {
	good := Ingredient{Name: Names{De: " Seitan "}, Synonyms: []string{"Weizenfleisch", "weizenfleisch", ""}, Dimension: quantity.Mass,
		Category: "chilled", Allergens: []string{"gluten"}, ExcludesDiets: []string{"gluten_free"},
		Packages: []Package{{Unit: quantity.Pack, Amount: big.NewRat(250, 1), ContentUnit: quantity.Gram}}}
	if err := Validate(&good); err != nil {
		t.Fatal(err)
	}
	if good.Name.De != "Seitan" || len(good.Synonyms) != 1 || good.Synonyms[0] != "weizenfleisch" {
		t.Fatalf("not normalized: %+v", good)
	}
	bad := Ingredient{Dimension: "weight", Category: "x", DensityGPerML: big.NewRat(-1, 1), ExcludesDiets: []string{"keto"},
		Packages: []Package{{Unit: quantity.Gram, Amount: big.NewRat(0, 1), ContentUnit: quantity.Can}}}
	err := Validate(&bad)
	var v household.ValidationError
	if !errors.As(err, &v) {
		t.Fatalf("want validation error, got %v", err)
	}
	fields := map[string]bool{}
	for _, f := range v {
		fields[f.Field] = true
	}
	for _, f := range []string{"/name", "/dimension", "/category", "/densityGPerMl", "/excludesDiets", "/packages/0/unit", "/packages/0/contentUnit", "/packages/0/amount"} {
		if !fields[f] {
			t.Errorf("missing error for %s in %v", f, v)
		}
	}
}

func TestParseCatalogRejectsBadData(t *testing.T) {
	for name, raw := range map[string]string{
		"license":   `{"license":"MIT","version":1,"ingredients":[]}`,
		"unknown":   `{"license":"CC0-1.0","version":1,"ingredients":[],"extra":1}`,
		"duplicate": `{"license":"CC0-1.0","version":1,"ingredients":[` + item("a") + `,` + item("a") + `]}`,
		"bad id":    `{"license":"CC0-1.0","version":1,"ingredients":[` + item("A b") + `]}`,
	} {
		if _, _, err := parseCatalog([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func item(id string) string {
	return `{"id":"` + id + `","name":{"de":"X","en":"X"},"synonyms":[],"dimension":"mass","category":"other","gramsPerPiece":null,"densityGPerMl":null,"packages":[],"allergens":[],"excludesDiets":[],"purchased":true}`
}

func TestNamesFor(t *testing.T) {
	if (Names{De: "Ei", En: "Egg"}).For("en") != "Egg" || (Names{De: "Ei"}).For("en") != "Ei" || (Names{En: "Egg"}).For("de") != "Egg" {
		t.Fatal("name fallback")
	}
}
