// SPDX-License-Identifier: MPL-2.0

package service

import (
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/quantity"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func (e *cycleEnv) shopping() ShoppingView {
	e.t.Helper()
	v, err := e.svc.ShoppingList(e.ctx, UserActor(e.members[0]), e.hh, week)
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

func itemByKey(v ShoppingView, key string) (storage.ShoppingItem, bool) {
	for _, it := range v.Items {
		if it.Key == key {
			return it, true
		}
	}
	return storage.ShoppingItem{}, false
}

// gramItem returns a computed item measured in grams.
func gramItem(t *testing.T, v ShoppingView) storage.ShoppingItem {
	t.Helper()
	for _, it := range v.Items {
		if !it.Manual && it.Unit == "g" && it.IngredientID != "" && DecodeComputed(it.Computed).Buy != "" {
			return it
		}
	}
	t.Fatal("no item in grams")
	return storage.ShoppingItem{}
}

func TestShoppingFollowsPlan(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	v := e.shopping()
	if v.List.PlanVersion != 1 || len(v.Items) == 0 {
		t.Fatalf("list: %+v, %d items", v.List, len(v.Items))
	}
	owner := e.members[0]
	it := gramItem(t, v)
	need, _ := new(big.Rat).SetString(DecodeComputed(it.Computed).Need)

	// A stock above the need leaves nothing to buy, never a negative amount.
	more := new(big.Rat).Add(need, big.NewRat(100, 1))
	if _, err := e.svc.SetPantry(e.ctx, owner, e.hh, it.IngredientID, "g", more.FloatString(0), ""); err != nil {
		t.Fatal(err)
	}
	cur, _ := itemByKey(e.shopping(), it.Key)
	if c := DecodeComputed(cur.Computed); c.ToBuy != "0" || c.Buy != "" && c.Buy != "0" {
		t.Fatalf("with stock: %+v", c)
	}

	// Check it, add a manual item, then lose the stock: more is needed
	// than was checked, which is a conflict, and both survive.
	checked := true
	if _, err := e.svc.ChangeItem(e.ctx, owner, e.hh, cur.ID, Precondition{Any: true}, ItemChange{Checked: &checked}); err != nil {
		t.Fatal(err)
	}
	manual, err := e.svc.AddManualItem(e.ctx, e.members[1], e.hh, week, "Kerzen", "2", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DeletePantry(e.ctx, owner, e.hh, it.IngredientID, "g"); err != nil {
		t.Fatal(err)
	}
	v = e.shopping()
	cur, _ = itemByKey(v, it.Key)
	if !cur.Checked || !cur.Conflict {
		t.Fatalf("after recompute: checked %v conflict %v", cur.Checked, cur.Conflict)
	}
	if _, ok := itemByKey(v, manual.Key); !ok {
		t.Fatal("manual item lost")
	}
	if _, err := e.svc.ChangeItem(e.ctx, owner, e.hh, cur.ID, Precondition{Any: true}, ItemChange{Acknowledge: true}); err != nil {
		t.Fatal(err)
	}
	if cur, _ = itemByKey(e.shopping(), it.Key); cur.Conflict {
		t.Fatal("conflict not acknowledged")
	}

	// Parallel edits of the manual item: the stale one is refused.
	n1, n2 := "Teelichter", "Kerzen, weiß"
	if _, err := e.svc.ChangeItem(e.ctx, owner, e.hh, manual.ID, Precondition{Version: manual.Version}, ItemChange{Name: &n1}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ChangeItem(e.ctx, e.members[1], e.hh, manual.ID, Precondition{Version: manual.Version}, ItemChange{Name: &n2}); !errors.Is(err, ErrVersionMismatch) {
		t.Fatalf("stale edit: %v", err)
	}
	if _, err := e.svc.ChangeItem(e.ctx, owner, e.hh, cur.ID, Precondition{Any: true}, ItemChange{Name: &n1}); !errors.Is(err, ErrNotManual) {
		t.Fatalf("rename computed: %v", err)
	}

	// Service accounts need shopping:read.
	if _, err := e.svc.ShoppingList(e.ctx, UserActor("stranger"), e.hh, week); err == nil {
		t.Fatal("stranger read the list")
	}
}

func TestShoppingOfflineOps(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	v := e.shopping()
	owner, other := e.members[0], e.members[1]
	manual, err := e.svc.AddManualItem(e.ctx, owner, e.hh, week, "Brot", "1", "bakery")
	if err != nil {
		t.Fatal(err)
	}
	// Someone online changes the amount meanwhile.
	two := "2"
	if _, err := e.svc.ChangeItem(e.ctx, other, e.hh, manual.ID, Precondition{Version: manual.Version}, ItemChange{Amount: &two}); err != nil {
		t.Fatal(err)
	}
	gone, err := e.svc.AddManualItem(e.ctx, owner, e.hh, week, "Milch", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DeleteItem(e.ctx, other, e.hh, gone.ID); err != nil {
		t.Fatal(err)
	}

	res, err := e.svc.ApplyOps(e.ctx, owner, e.hh, week, []Op{
		{ID: "1", Kind: "check", ItemID: v.Items[0].ID},
		{ID: "2", Kind: "set_amount", ItemID: manual.ID, Version: manual.Version, Amount: "3"},
		{ID: "3", Kind: "check", ItemID: gone.ID},
		{ID: "4", Kind: "add", Name: "Äpfel", Amount: "1 kg"},
		{ID: "5", Kind: "fly"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"applied", "conflict", "gone", "applied", "invalid"}
	for i, r := range res {
		if r.Status != want[i] {
			t.Fatalf("op %s: %s (%s), want %s", r.ID, r.Status, r.Error, want[i])
		}
	}
	if res[1].Item == nil || res[1].Item.Amount != "2" {
		t.Fatalf("conflict without the current item: %+v", res[1].Item)
	}
	if !res[0].Item.Checked || res[0].Item.CheckedBy != owner {
		t.Fatalf("check: %+v", res[0].Item)
	}
}

func TestMarkCookedUsesPantryOnce(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	owner := e.members[0]
	p := e.plan(0)
	ck := p.Content.Cookings[0]
	content, err := scaledContent(e.ctx, e.db.R, ck.Dish.RecipeID, ck.Dish.Version, ck.Servings)
	if err != nil {
		t.Fatal(err)
	}
	var ingID string
	for _, l := range content.Ingredients {
		if l.Unit == "g" && l.IngredientID != "" {
			ingID = l.IngredientID
			break
		}
	}
	if ingID == "" {
		t.Skip("first dish has no ingredient in grams")
	}
	if _, err := e.svc.SetPantry(e.ctx, owner, e.hh, ingID, "g", "5", "1000"); err != nil {
		t.Fatal(err)
	}
	// Below the minimum: restocking shows up on the list.
	if _, ok := itemByKey(e.shopping(), "restock:"+ingID+":g"); !ok {
		t.Fatal("no restock item below the minimum")
	}
	e.clock.t = e.clock.t.Add(10 * 24 * time.Hour)
	if err := e.svc.MarkCooked(e.ctx, owner, e.hh, week, ck.Slot.Index); err != nil {
		t.Fatal(err)
	}
	got, err := storage.GetPantryItem(e.ctx, e.db.R, e.hh, ingID, "g")
	if err != nil {
		t.Fatal(err)
	}
	if got.Amount.Sign() != 0 {
		t.Fatalf("stock %s, want 0 (clamped)", got.Amount.RatString())
	}
	if err := e.svc.MarkCooked(e.ctx, owner, e.hh, week, ck.Slot.Index); !errors.Is(err, ErrConflict) {
		t.Fatalf("second cooked: %v", err)
	}
}

func TestShoppingText(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	if _, err := e.svc.AddManualItem(e.ctx, e.members[0], e.hh, week, "Kerzen", "2", ""); err != nil {
		t.Fatal(err)
	}
	text, err := e.svc.ShoppingText(e.ctx, UserActor(e.members[0]), e.hh, week, "de")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Sonstiges\n") || !strings.Contains(text, "- Kerzen: 2\n") || !strings.HasPrefix(text, "Obst & Gemüse\n") {
		t.Fatalf("text:\n%s", text)
	}
	t.Log("\n" + text)
}

func TestFormatBuy(t *testing.T) {
	for _, c := range []struct {
		a    *big.Rat
		u    quantity.Unit
		lang string
		want string
	}{
		{big.NewRat(1000, 3), quantity.Gram, "de", "334 g"},
		{big.NewRat(1250, 1), quantity.Gram, "de", "1,25 kg"},
		{big.NewRat(1500, 1), quantity.Milliliter, "en", "1.5 l"},
		{big.NewRat(3, 2), quantity.Piece, "de", "1,5 Stück"},
		{big.NewRat(2, 1), quantity.Can, "en", "2 can"},
	} {
		if got := formatBuy(c.a, c.u, c.lang); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.a.RatString(), c.u, got, c.want)
		}
	}
}

// A dish that was cooked has used its ingredients: they do not come back on
// the list once the pantry is booked down, and bought ones do not go into
// the pantry as unused.
func TestCookedDishLeavesTheList(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	owner := e.members[0]
	ck := e.plan(0).Content.Cookings[0]
	// Items needed by this dish alone: one covered by the pantry, one bought.
	var covered, bought storage.ShoppingItem
	for _, it := range e.shopping().Items {
		c := DecodeComputed(it.Computed)
		if len(c.Sources) != 1 || c.Sources[0].DishID != ck.Dish.ID || !pantryUnit(it.Unit) || c.Buy == "" {
			continue
		}
		if covered.ID == "" {
			covered = it
		} else if bought.ID == "" {
			bought = it
		}
	}
	if bought.ID == "" {
		t.Skip("the first dish has fewer than two items of its own")
	}
	need := DecodeComputed(covered.Computed).Need
	if _, err := e.svc.SetPantry(e.ctx, owner, e.hh, covered.IngredientID, covered.Unit, need, ""); err != nil {
		t.Fatal(err)
	}
	if it, _ := itemByKey(e.shopping(), covered.Key); DecodeComputed(it.Computed).ToBuy != "0" {
		t.Fatalf("covered by the pantry: to buy %s", DecodeComputed(it.Computed).ToBuy)
	}
	yes := true
	if _, err := e.svc.ChangeItem(e.ctx, owner, e.hh, bought.ID, Precondition{Any: true}, ItemChange{Checked: &yes}); err != nil {
		t.Fatal(err)
	}
	e.clock.t = e.clock.t.Add(10 * 24 * time.Hour)
	if err := e.svc.MarkCooked(e.ctx, owner, e.hh, week, ck.Slot.Index); err != nil {
		t.Fatal(err)
	}
	v := e.shopping()
	if it, ok := itemByKey(v, covered.Key); ok {
		t.Fatalf("the pantry item is back on the list: to buy %s", DecodeComputed(it.Computed).ToBuy)
	}
	it, ok := itemByKey(v, bought.Key)
	if !ok || !it.Checked || it.Obsolete || it.Stocked != "" {
		t.Fatalf("bought item after cooking: present %v, checked %v, obsolete %v, stocked %q", ok, it.Checked, it.Obsolete, it.Stocked)
	}
	if p, err := storage.GetPantryItem(e.ctx, e.db.R, e.hh, bought.IngredientID, bought.Unit); err == nil && p.Amount.Sign() != 0 {
		t.Fatalf("the cooked dish's bought item went into the pantry: %s", p.Amount.RatString())
	}
}

// A list marked stale (e.g. by a migration after the computation changed)
// is computed again on the next read; checked items stay checked.
func TestStaleListIsComputedAgain(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	owner := e.members[0]
	items := e.shopping().Items
	var target, checked storage.ShoppingItem
	for _, it := range items {
		c := DecodeComputed(it.Computed)
		if it.IngredientID == "" || !pantryUnit(it.Unit) || c.Need == "" || c.ToBuy == "0" {
			continue
		}
		if target.ID == "" {
			target = it
		} else if checked.ID == "" {
			checked = it
		}
	}
	if checked.ID == "" {
		t.Skip("fewer than two items to buy")
	}
	yes := true
	if _, err := e.svc.ChangeItem(e.ctx, owner, e.hh, checked.ID, Precondition{Any: true}, ItemChange{Checked: &yes}); err != nil {
		t.Fatal(err)
	}
	// The pantry changes behind the list's back, as an older computation
	// would have left it.
	need, _ := new(big.Rat).SetString(DecodeComputed(target.Computed).Need)
	if err := storage.PutPantryItem(e.ctx, e.db.W, storage.PantryItem{HouseholdID: e.hh, IngredientID: target.IngredientID, Unit: target.Unit, Amount: need}, e.clock.t); err != nil {
		t.Fatal(err)
	}
	if it, _ := itemByKey(e.shopping(), target.Key); DecodeComputed(it.Computed).ToBuy == "0" {
		t.Fatal("recomputed without being stale")
	}
	if _, err := e.db.W.ExecContext(e.ctx, `UPDATE shopping_lists SET stale = 1 WHERE household_id = ?`, e.hh); err != nil {
		t.Fatal(err)
	}
	v := e.shopping()
	if it, _ := itemByKey(v, target.Key); DecodeComputed(it.Computed).ToBuy != "0" {
		t.Fatalf("stale list not computed again: to buy %s", DecodeComputed(it.Computed).ToBuy)
	}
	if it, _ := itemByKey(v, checked.Key); !it.Checked {
		t.Fatal("the checked item lost its check")
	}
	if l, err := storage.GetShoppingList(e.ctx, e.db.R, e.hh, week); err != nil || l.Stale {
		t.Fatalf("still stale: %v", err)
	}
}
