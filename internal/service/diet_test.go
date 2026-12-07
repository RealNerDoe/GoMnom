// SPDX-License-Identifier: MPL-2.0

package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/recipe"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func TestDietValidationAndPrivacy(t *testing.T) {
	e := newCycleEnv(t, 2, false)
	me := e.members[1]
	d, err := e.svc.MyDiet(e.ctx, me)
	if err != nil || len(d.Allergens) != 0 || len(d.Excluded) != 0 {
		t.Fatalf("empty diet: %+v %v", d, err)
	}
	var ve *ValidationError
	if _, err := e.svc.SetMyDiet(e.ctx, me, []string{"chocolate"}, nil); !errors.As(err, &ve) {
		t.Fatalf("unknown allergen: %v", err)
	}
	if _, err := e.svc.SetMyDiet(e.ctx, me, nil, []string{"no-such-ingredient"}); !errors.As(err, &ve) {
		t.Fatalf("unknown ingredient: %v", err)
	}
	many := make([]string, MaxExcludedIngredients+1)
	for i := range many {
		many[i] = fmt.Sprintf("x%d", i)
	}
	if _, err := e.svc.SetMyDiet(e.ctx, me, nil, many); !errors.As(err, &ve) {
		t.Fatalf("too many: %v", err)
	}
	d, err = e.svc.SetMyDiet(e.ctx, me, []string{"nuts"}, []string{"apple", "apple"})
	if err != nil || !slices.Equal(d.Allergens, []string{"nuts"}) || len(d.Excluded) != 1 || d.Excluded[0].ID != "apple" || d.Excluded[0].Names.De == "" {
		t.Fatalf("saved: %+v %v", d, err)
	}
	// The audit notes the change, never the values.
	var details string
	if err := e.db.R.QueryRowContext(e.ctx, `SELECT details FROM audit_events WHERE action = 'account.diet_changed'`).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(details, "nuts") || strings.Contains(details, "apple") {
		t.Fatalf("audit leaks values: %s", details)
	}
	// The rules belong to the account: they apply in a second household too.
	other, err := e.svc.CreateHousehold(e.ctx, me, "Zweitwohnung", "Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	m, err := storage.GetMembership(e.ctx, e.db.R, other.ID, me)
	if err != nil || !slices.Equal(m.Allergens, []string{"nuts"}) || !slices.Equal(m.ExcludedIngredients, []string{"apple"}) {
		t.Fatalf("second household: %+v %v", m, err)
	}
}

// An excluded ingredient keeps every recipe with it out of the vote.
func TestExcludedIngredientKeepsRecipesOut(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	if _, err := e.svc.SetMyDiet(e.ctx, e.members[1], nil, []string{"onion"}); err != nil {
		t.Fatal(err)
	}
	e.tick(at(2026, 12, 6, 9, 0))
	n := 0
	for _, class := range Classes {
		for _, p := range e.proposals(class) {
			v, err := storage.GetRecipeVersion(e.ctx, e.db.R, p.RecipeID, p.RecipeVersion)
			if err != nil {
				t.Fatal(err)
			}
			var c recipe.Content
			if err := json.Unmarshal(v.Content, &c); err != nil {
				t.Fatal(err)
			}
			if slices.ContainsFunc(c.Ingredients, func(l recipe.Line) bool { return l.IngredientID == "onion" }) {
				t.Fatalf("%s contains the excluded onion", c.Title)
			}
			n++
		}
	}
	if n == 0 {
		t.Fatal("no proposals at all")
	}
}
