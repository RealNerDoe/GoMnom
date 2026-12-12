// SPDX-License-Identifier: MPL-2.0

// Package shopping turns a meal plan into a shopping list. Build is a
// pure function: it adds up what the cooked recipes need (exact
// fractions), converts into the unit the ingredient is bought in where
// the catalog has the factors, subtracts the pantry (never below zero),
// rounds up to the package sizes on sale with the least surplus and
// estimates the cost from the household's prices.
//
// Nothing is dropped: amounts that cannot be converted stay separate
// items in their own unit ("2 pieces" next to "150 g"), and unknown
// ingredients or units are listed for review.
package shopping

import (
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/estimate"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
)

// Cooking is one dish of the plan with its recipe scaled to the planned
// portions.
type Cooking struct {
	DishID  string
	Title   string
	Content recipe.Content
}

// Source traces an amount back to a dish.
type Source struct {
	DishID string        `json:"dishId"`
	Title  string        `json:"title"`
	Amount string        `json:"amount"` // exact, in the line's unit
	Unit   quantity.Unit `json:"unit"`
	Name   string        `json:"name"` // as written in the recipe
}

// PackagePick is a chosen package size and how many of it to buy.
type PackagePick struct {
	Unit        quantity.Unit `json:"unit"`
	Content     *big.Rat      `json:"-"`
	ContentUnit quantity.Unit `json:"contentUnit"`
	Count       int           `json:"count"`
}

// Item is one line of the shopping list.
type Item struct {
	Key          string        // ingredient ID + ":" + unit; "review:…" for unknowns
	IngredientID string        // empty for review items
	Name         string        // catalog name, or the text as written
	Category     string        // shopping section
	Unit         quantity.Unit // g, ml or piece (to-taste: the pantry unit); empty for review items
	Need         *big.Rat      // what the plan needs
	Stock        *big.Rat      // taken from the pantry (≤ Need)
	ToBuy        *big.Rat      // Need - Stock, never negative
	Packages     []PackagePick // empty: buy ToBuy loose
	Buy          *big.Rat      // what is actually bought (package contents or ToBuy)
	CostMinor    *int64        // nil: unknown, never 0 for "no price"
	PriceBasis   *estimate.Price
	ToTaste      bool // only "to taste" or "a pinch": buy if the pantry has none (ToBuy 0 when it has some)
	Review       bool // unknown ingredient or unit: check by hand
	Optional     bool // every use is optional
	Sources      []Source
}

// List is the computed shopping list.
type List struct {
	Items      []Item
	TotalMinor *int64 // nil if any item to buy has no usable price
	KnownMinor int64
	Unpriced   int // items to buy without a usable price
}

// Pantry holds stock per ingredient and unit (g, ml or piece).
type Pantry map[string]map[quantity.Unit]*big.Rat

// shoppingUnit is the base unit an ingredient is bought in.
func shoppingUnit(ing catalog.Ingredient) quantity.Unit {
	switch ing.Dimension {
	case quantity.Volume:
		return quantity.Milliliter
	case quantity.Count:
		return quantity.Piece
	}
	return quantity.Gram
}

// Convert expresses q in target (g, ml or piece) using the ingredient's
// facts; ok is false when a factor is missing.
func Convert(q quantity.Quantity, target quantity.Unit, ing catalog.Ingredient) (*big.Rat, bool) {
	return convert(q, target, ing)
}

func convert(q quantity.Quantity, target quantity.Unit, ing catalog.Ingredient) (*big.Rat, bool) {
	b := q.Base()
	if b.Amount == nil {
		return nil, false
	}
	if b.Unit == target {
		return b.Amount, true
	}
	if b.Unit == quantity.Can || b.Unit == quantity.Pack || b.Unit == quantity.Bunch {
		for _, p := range ing.Packages {
			if p.Unit == b.Unit {
				return convert(quantity.Quantity{Amount: new(big.Rat).Mul(b.Amount, p.Amount), Unit: p.ContentUnit}, target, ing)
			}
		}
		return nil, false
	}
	grams, err := q.ToMass(ing.Facts())
	if err != nil {
		return nil, false
	}
	switch target {
	case quantity.Gram:
		return grams.Amount, true
	case quantity.Milliliter:
		if ing.DensityGPerML != nil && ing.DensityGPerML.Sign() > 0 {
			return new(big.Rat).Quo(grams.Amount, ing.DensityGPerML), true
		}
	case quantity.Piece:
		if ing.GramsPerPiece != nil && ing.GramsPerPiece.Sign() > 0 {
			return new(big.Rat).Quo(grams.Amount, ing.GramsPerPiece), true
		}
	}
	return nil, false
}

// Build computes the shopping list.
func Build(cookings []Cooking, lookup recipe.Lookup, pantry Pantry, prices map[string]estimate.Price) List {
	items := map[string]*Item{}
	var order []string
	get := func(key string, init Item) *Item {
		it, ok := items[key]
		if !ok {
			init.Key, init.Optional = key, true
			it = &init
			items[key] = it
			order = append(order, key)
		}
		return it
	}
	for _, c := range cookings {
		for _, l := range c.Content.Ingredients {
			src := Source{DishID: c.DishID, Title: c.Title, Amount: l.Amount, Unit: l.Unit, Name: l.Name}
			ing, known := catalog.Ingredient{}, false
			if l.IngredientID != "" {
				ing, known = lookup(l.IngredientID)
			}
			if known && !ing.Purchased {
				continue // tap water and the like
			}
			if !known {
				key := "review:" + catalog.Normalize(l.Name)
				it := get(key, Item{Name: l.Name, Category: "other", Review: true})
				it.Sources = append(it.Sources, src)
				it.Optional = it.Optional && l.Optional
				continue
			}
			name := ing.Name.For("de")
			if l.Unit == quantity.ToTaste || l.Unit == quantity.Pinch {
				it := get(ing.ID+":to-taste", Item{IngredientID: ing.ID, Name: name, Category: ing.Category, Unit: shoppingUnit(ing), ToTaste: true})
				it.Sources = append(it.Sources, src)
				it.Optional = it.Optional && l.Optional
				continue
			}
			a, err := quantity.UnmarshalAmount(l.Amount)
			if err != nil || a == nil {
				it := get("review:"+ing.ID+":"+string(l.Unit), Item{Name: name, Category: ing.Category, Review: true})
				it.Sources = append(it.Sources, src)
				continue
			}
			q := quantity.Quantity{Amount: a, Unit: l.Unit}
			target := shoppingUnit(ing)
			amount, ok := convert(q, target, ing)
			if !ok {
				// Keep it apart in its own base unit, e.g. pieces of an
				// ingredient bought by weight without a weight per piece.
				target = q.Base().Unit
				if amount, ok = convert(q, target, ing); !ok {
					it := get("review:"+ing.ID+":"+string(l.Unit), Item{Name: name, Category: ing.Category, Review: true})
					it.Sources = append(it.Sources, src)
					continue
				}
			}
			it := get(ing.ID+":"+string(target), Item{IngredientID: ing.ID, Name: name, Category: ing.Category, Unit: target, Need: new(big.Rat)})
			it.Need.Add(it.Need, amount)
			it.Sources = append(it.Sources, src)
			it.Optional = it.Optional && l.Optional
		}
	}

	var list List
	for _, key := range order {
		it := items[key]
		if it.ToTaste && inStock(pantry[it.IngredientID]) {
			// Any stock is enough to season by taste: nothing to buy.
			it.ToBuy, it.Buy = new(big.Rat), new(big.Rat)
		}
		if it.Need != nil {
			ing, _ := lookup(it.IngredientID)
			finish(it, ing, pantry, prices[it.IngredientID])
			if it.ToBuy.Sign() > 0 {
				if it.CostMinor == nil {
					list.Unpriced++
				} else {
					list.KnownMinor += *it.CostMinor
				}
			}
		}
		list.Items = append(list.Items, *it)
	}
	if list.Unpriced == 0 {
		t := list.KnownMinor
		list.TotalMinor = &t
	}
	slices.SortStableFunc(list.Items, func(a, b Item) int {
		if c := slices.Index(catalog.Categories, a.Category) - slices.Index(catalog.Categories, b.Category); c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return list
}

// finish applies pantry, packages and price to an item with an amount.
func finish(it *Item, ing catalog.Ingredient, pantry Pantry, price estimate.Price) {
	stock := new(big.Rat)
	if s := pantry[it.IngredientID][it.Unit]; s != nil && s.Sign() > 0 {
		stock.Set(s)
	}
	if stock.Cmp(it.Need) > 0 {
		stock.Set(it.Need)
	}
	it.Stock = stock
	it.ToBuy = new(big.Rat).Sub(it.Need, stock)
	if it.ToBuy.Sign() <= 0 {
		it.ToBuy.SetInt64(0)
		it.Buy = new(big.Rat)
		zero := int64(0)
		it.CostMinor = &zero
		return
	}
	it.Packages = pickPackages(it.ToBuy, it.Unit, ing)
	if len(it.Packages) > 0 {
		it.Buy = new(big.Rat)
		for _, p := range it.Packages {
			it.Buy.Add(it.Buy, new(big.Rat).Mul(p.Content, big.NewRat(int64(p.Count), 1)))
		}
	} else if it.Unit == quantity.Piece {
		// Whole pieces only.
		it.Buy = new(big.Rat).SetInt(ceil(it.ToBuy))
	} else {
		it.Buy = new(big.Rat).Set(it.ToBuy)
	}
	it.CostMinor, it.PriceBasis = cost(it, ing, price)
}

func ceil(r *big.Rat) *big.Int {
	q, m := new(big.Int).QuoRem(r.Num(), r.Denom(), new(big.Int))
	if m.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}

// maxPackages bounds the search; larger needs are bought loose.
const maxPackages = 40

// pickPackages finds the combination of package sizes that covers need
// with the least surplus; among equal surplus, fewer packages win.
func pickPackages(need *big.Rat, unit quantity.Unit, ing catalog.Ingredient) []PackagePick {
	type size struct {
		pick    PackagePick
		content *big.Rat // in the item's unit
	}
	var sizes []size
	for _, p := range ing.Packages {
		c, ok := convert(quantity.Quantity{Amount: p.Amount, Unit: p.ContentUnit}, unit, ing)
		if !ok || c.Sign() <= 0 || p.ContentUnit.Dimension() != unit.Dimension() {
			continue
		}
		sizes = append(sizes, size{PackagePick{Unit: p.Unit, Content: c, ContentUnit: unit}, c})
	}
	if len(sizes) == 0 {
		return nil
	}
	counts := make([]int, len(sizes))
	var best []int
	var bestSurplus *big.Rat
	bestN := math.MaxInt
	var rec func(i int, total *big.Rat, n int)
	rec = func(i int, total *big.Rat, n int) {
		if n > maxPackages {
			return
		}
		if total.Cmp(need) >= 0 {
			surplus := new(big.Rat).Sub(total, need)
			if best == nil || surplus.Cmp(bestSurplus) < 0 || (surplus.Cmp(bestSurplus) == 0 && n < bestN) {
				best, bestSurplus, bestN = slices.Clone(counts), surplus, n
			}
			return
		}
		if i == len(sizes) {
			return
		}
		// Try 0…k of this size, where k packages alone would cover the rest.
		rest := new(big.Rat).Sub(need, total)
		k := int(ceil(new(big.Rat).Quo(rest, sizes[i].content)).Int64())
		for c := 0; c <= k && n+c <= maxPackages; c++ {
			counts[i] = c
			rec(i+1, new(big.Rat).Add(total, new(big.Rat).Mul(sizes[i].content, big.NewRat(int64(c), 1))), n+c)
		}
		counts[i] = 0
	}
	rec(0, new(big.Rat), 0)
	if best == nil {
		return nil
	}
	var out []PackagePick
	for i, c := range best {
		if c > 0 {
			p := sizes[i].pick
			p.Count = c
			out = append(out, p)
		}
	}
	return out
}

// cost prices what is bought: per package when the price is per package
// unit, otherwise by amount. Unknown or unconvertible prices give nil.
func cost(it *Item, ing catalog.Ingredient, price estimate.Price) (*int64, *estimate.Price) {
	if price.Amount == nil || price.Amount.Sign() <= 0 {
		return nil, nil
	}
	total := new(big.Rat)
	if len(it.Packages) > 0 && (price.Unit == quantity.Can || price.Unit == quantity.Pack || price.Unit == quantity.Bunch) {
		for _, p := range it.Packages {
			if p.Unit != price.Unit {
				return nil, nil
			}
			total.Add(total, new(big.Rat).Mul(big.NewRat(int64(p.Count)*price.Minor, 1), new(big.Rat).Inv(price.Amount)))
		}
	} else {
		per, ok := convert(quantity.Quantity{Amount: price.Amount, Unit: price.Unit}, it.Unit, ing)
		if !ok || per.Sign() <= 0 {
			return nil, nil
		}
		total.Mul(new(big.Rat).Quo(it.Buy, per), big.NewRat(price.Minor, 1))
	}
	f, _ := total.Float64()
	c := int64(math.Round(f))
	p := price
	return &c, &p
}

// Text renders the list for copying: one line per item to buy, grouped by
// section, review items last.
func Text(l List, section func(string) string, format func(*big.Rat, quantity.Unit) string) string {
	var b strings.Builder
	current := ""
	var review []string
	for _, it := range l.Items {
		if it.Review {
			review = append(review, "- "+it.Name)
			continue
		}
		if it.Need != nil && it.ToBuy.Sign() == 0 {
			continue
		}
		if it.Category != current {
			if current != "" {
				b.WriteString("\n")
			}
			current = it.Category
			b.WriteString(section(current) + "\n")
		}
		switch {
		case it.ToTaste:
			fmt.Fprintf(&b, "- %s\n", it.Name)
		case len(it.Packages) > 0:
			var parts []string
			for _, p := range it.Packages {
				parts = append(parts, fmt.Sprintf("%d × %s", p.Count, format(p.Content, p.ContentUnit)))
			}
			fmt.Fprintf(&b, "- %s: %s\n", it.Name, strings.Join(parts, " + "))
		default:
			fmt.Fprintf(&b, "- %s: %s\n", it.Name, format(it.Buy, it.Unit))
		}
	}
	if len(review) > 0 {
		b.WriteString("\n" + section("review") + "\n" + strings.Join(review, "\n") + "\n")
	}
	return b.String()
}

// inStock reports whether the pantry holds any of an ingredient.
func inStock(units map[quantity.Unit]*big.Rat) bool {
	for _, a := range units {
		if a != nil && a.Sign() > 0 {
			return true
		}
	}
	return false
}
