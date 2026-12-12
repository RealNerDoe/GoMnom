// SPDX-License-Identifier: MPL-2.0

package shopping

import (
	"math/big"
	"strings"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/estimate"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
)

func lookup(t *testing.T, extra ...catalog.Ingredient) recipe.Lookup {
	t.Helper()
	ings, _, err := catalog.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]catalog.Ingredient{}
	for _, i := range append(ings, extra...) {
		m[i.ID] = i
	}
	return func(id string) (catalog.Ingredient, bool) { i, ok := m[id]; return i, ok }
}

func r(s string) *big.Rat { v, _ := new(big.Rat).SetString(s); return v }

func line(id, amount string, unit quantity.Unit) recipe.Line {
	return recipe.Line{IngredientID: id, Name: id, Amount: amount, Unit: unit}
}

func find(t *testing.T, l List, key string) Item {
	t.Helper()
	for _, it := range l.Items {
		if it.Key == key {
			return it
		}
	}
	t.Fatalf("no item %s in %v", key, keys(l))
	return Item{}
}

func keys(l List) []string {
	var out []string
	for _, it := range l.Items {
		out = append(out, it.Key)
	}
	return out
}

func TestScalingIsExact(t *testing.T) {
	c := recipe.Content{Servings: 2, Ingredients: []recipe.Line{line("garam_masala", "1/3", quantity.Teaspoon), line("red_lentils", "125", quantity.Gram)}}
	scaled, err := c.Scale(4)
	if err != nil {
		t.Fatal(err)
	}
	l := Build([]Cooking{{DishID: "d", Title: "Dal", Content: scaled}}, lookup(t), nil, nil)
	// 2/3 tsp = 10/3 ml × 1/2 g/ml = 5/3 g, exactly.
	if got := find(t, l, "garam_masala:g").Need; got.Cmp(r("5/3")) != 0 {
		t.Fatalf("spice: %v", got)
	}
	if got := find(t, l, "red_lentils:g").Need; got.Cmp(r("250")) != 0 {
		t.Fatalf("lentils: %v", got)
	}
}

func TestUnitsAndFactors(t *testing.T) {
	// A mass ingredient without a weight per piece: grams and kilograms add
	// up, pieces stay a separate item.
	cooks := []Cooking{
		{DishID: "a", Title: "A", Content: recipe.Content{Ingredients: []recipe.Line{line("ginger", "20", quantity.Gram), line("potato", "1", quantity.Kilogram)}}},
		{DishID: "b", Title: "B", Content: recipe.Content{Ingredients: []recipe.Line{line("ginger", "1/50", quantity.Kilogram), line("ginger", "2", quantity.Piece),
			line("potato", "2", quantity.Piece)}}},
	}
	l := Build(cooks, lookup(t), nil, nil)
	if got := find(t, l, "ginger:g").Need; got.Cmp(r("40")) != 0 {
		t.Fatalf("ginger g + kg: %v", got)
	}
	if got := find(t, l, "ginger:piece").Need; got.Cmp(r("2")) != 0 {
		t.Fatalf("ginger pieces kept apart: %v", got)
	}
	// Potatoes have 150 g per piece: pieces convert into grams.
	if got := find(t, l, "potato:g").Need; got.Cmp(r("1300")) != 0 {
		t.Fatalf("potatoes: %v", got)
	}
	// Tablespoons of oil become milliliters.
	l = Build([]Cooking{{Content: recipe.Content{Ingredients: []recipe.Line{line("olive_oil", "2", quantity.Tablespoon), line("olive_oil", "1/10", quantity.Liter)}}}},
		lookup(t), nil, nil)
	if got := find(t, l, "olive_oil:ml").Need; got.Cmp(r("130")) != 0 {
		t.Fatalf("oil: %v", got)
	}
}

func TestPantryNeverNegative(t *testing.T) {
	cooks := []Cooking{{Content: recipe.Content{Ingredients: []recipe.Line{line("red_lentils", "250", quantity.Gram), line("rice", "300", quantity.Gram)}}}}
	pantry := Pantry{"red_lentils": {quantity.Gram: r("1000")}, "rice": {quantity.Gram: r("100")}}
	l := Build(cooks, lookup(t), pantry, nil)
	lentils := find(t, l, "red_lentils:g")
	if lentils.ToBuy.Sign() != 0 || lentils.Stock.Cmp(r("250")) != 0 || len(lentils.Packages) != 0 {
		t.Fatalf("lentils: %+v", lentils)
	}
	if rice := find(t, l, "rice:g"); rice.ToBuy.Cmp(r("200")) != 0 || rice.Stock.Cmp(r("100")) != 0 {
		t.Fatalf("rice: %+v", rice)
	}
}

func TestPackageRounding(t *testing.T) {
	// Cream sold as 200 ml and 500 ml: 650 ml → 500 + 200 (50 surplus)
	// beats 4 × 200 (150 surplus) and 2 × 500 (350 surplus).
	cream := catalog.Ingredient{ID: "cream2", Name: catalog.Names{De: "Sahne"}, Dimension: quantity.Volume, Category: "chilled", Purchased: true,
		DensityGPerML: r("1"), Packages: []catalog.Package{
			{Unit: quantity.Pack, Amount: r("200"), ContentUnit: quantity.Milliliter},
			{Unit: quantity.Pack, Amount: r("500"), ContentUnit: quantity.Milliliter},
		}}
	cooks := []Cooking{{Content: recipe.Content{Ingredients: []recipe.Line{line("cream2", "650", quantity.Milliliter)}}}}
	l := Build(cooks, lookup(t, cream), nil, nil)
	it := find(t, l, "cream2:ml")
	if len(it.Packages) != 2 || it.Buy.Cmp(r("700")) != 0 {
		t.Fatalf("packages: %+v buy %v", it.Packages, it.Buy)
	}
	// 1000 ml: 2 × 500 (no surplus, two packages) beats 5 × 200.
	cooks[0].Content.Ingredients[0].Amount = "1000"
	it = find(t, Build(cooks, lookup(t, cream), nil, nil), "cream2:ml")
	if len(it.Packages) != 1 || it.Packages[0].Count != 2 || it.Buy.Cmp(r("1000")) != 0 {
		t.Fatalf("1000 ml: %+v", it.Packages)
	}
	// Cans of tomatoes: 1 can + 200 g → 2 cans of 400 g.
	cooks = []Cooking{{Content: recipe.Content{Ingredients: []recipe.Line{line("canned_tomatoes", "1", quantity.Can), line("canned_tomatoes", "200", quantity.Gram)}}}}
	it = find(t, Build(cooks, lookup(t), nil, nil), "canned_tomatoes:g")
	if it.Need.Cmp(r("600")) != 0 || len(it.Packages) != 1 || it.Packages[0].Count != 2 {
		t.Fatalf("tomatoes: need %v packages %+v", it.Need, it.Packages)
	}
	// Pieces are bought whole.
	cooks = []Cooking{{Content: recipe.Content{Ingredients: []recipe.Line{line("onion", "3/2", quantity.Piece)}}}}
	if it := find(t, Build(cooks, lookup(t), nil, nil), "onion:piece"); it.Buy.Cmp(r("2")) != 0 {
		t.Fatalf("onions: %v", it.Buy)
	}
}

func TestReviewToTasteAndWater(t *testing.T) {
	cooks := []Cooking{{DishID: "d", Title: "Dal", Content: recipe.Content{Ingredients: []recipe.Line{
		{Name: "Curryblätter", Amount: "5", Unit: quantity.Piece},
		line("salt", "", quantity.ToTaste),
		line("water", "500", quantity.Milliliter),
		line("lettuce", "1", quantity.Teaspoon), // no factor for teaspoons of lettuce
	}}}}
	l := Build(cooks, lookup(t), nil, nil)
	if it := find(t, l, "review:curryblätter"); !it.Review || len(it.Sources) != 1 || it.Sources[0].Title != "Dal" {
		t.Fatalf("review: %+v", it)
	}
	if it := find(t, l, "salt:to-taste"); !it.ToTaste || it.ToBuy != nil || it.Unit != quantity.Gram {
		t.Fatalf("salt without stock is to buy, in grams for the pantry: %+v", it)
	}
	// Any stock of it is enough to season by taste.
	at := Build(cooks, lookup(t), Pantry{"salt": {quantity.Gram: r("1")}}, nil)
	if it := find(t, at, "salt:to-taste"); it.ToBuy == nil || it.ToBuy.Sign() != 0 || it.Buy.Sign() != 0 {
		t.Fatalf("salt at home: %+v", it)
	}
	if it := find(t, Build(cooks, lookup(t), Pantry{"salt": {quantity.Gram: r("0")}}, nil), "salt:to-taste"); it.ToBuy != nil {
		t.Fatalf("salt with zero stock: %+v", it)
	}
	for _, k := range keys(l) {
		if strings.HasPrefix(k, "water") {
			t.Fatal("tap water on the list")
		}
	}
	// Teaspoons of lettuce have no conversion: kept as milliliters, not dropped.
	if it := find(t, l, "lettuce:ml"); it.Need.Cmp(r("5")) != 0 {
		t.Fatalf("lettuce: %+v", it)
	}
}

func TestCost(t *testing.T) {
	cooks := []Cooking{{Content: recipe.Content{Ingredients: []recipe.Line{
		line("red_lentils", "250", quantity.Gram), line("coconut_milk", "1", quantity.Can), line("onion", "2", quantity.Piece),
	}}}}
	prices := map[string]estimate.Price{
		"red_lentils":  {Minor: 199, Amount: r("500"), Unit: quantity.Gram},   // bought: 1 pack of 500 g → 199
		"coconut_milk": {Minor: 129, Amount: r("1"), Unit: quantity.Can},      // 1 can → 129
		"onion":        {Minor: 149, Amount: r("1"), Unit: quantity.Kilogram}, // 2 × 110 g → 32.78
	}
	l := Build(cooks, lookup(t), nil, prices)
	if c := find(t, l, "red_lentils:g").CostMinor; c == nil || *c != 199 {
		t.Fatalf("lentils cost: %v", c)
	}
	if l.TotalMinor == nil || *l.TotalMinor != 199+129+33 {
		t.Fatalf("total: %v (known %d)", l.TotalMinor, l.KnownMinor)
	}
	delete(prices, "onion")
	l = Build(cooks, lookup(t), nil, prices)
	if l.TotalMinor != nil || l.Unpriced != 1 || l.KnownMinor != 328 {
		t.Fatalf("unknown price must not count as 0: %+v", l)
	}
	text := Text(l, func(s string) string { return "## " + s }, func(a *big.Rat, u quantity.Unit) string { return a.RatString() + " " + string(u) })
	if !strings.Contains(text, "## canned") || !strings.Contains(text, "Kokosmilch: 1 × 400 ml") || !strings.Contains(text, "Zwiebel: 2 piece") {
		t.Fatalf("text:\n%s", text)
	}
}
