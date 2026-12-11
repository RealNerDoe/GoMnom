// SPDX-License-Identifier: MPL-2.0

package service

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/estimate"
	"github.com/RealNerDoe/GoMnom/internal/macros"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// giveNutrition stores the same per-100-g values for every catalog
// ingredient, except the ones named in unknown.
func (e *cycleEnv) giveNutrition(unknown ...string) {
	e.t.Helper()
	ings, err := storage.ListIngredients(e.ctx, e.db.R, e.hh)
	if err != nil {
		e.t.Fatal(err)
	}
	skip := map[string]bool{}
	for _, id := range unknown {
		skip[id] = true
	}
	for _, i := range ings {
		if skip[i.ID] {
			continue
		}
		// 20 g protein, 10 g fat, 30 g carbs, 5 g fiber: 80 + 90 + 120 = 290 kcal.
		n := estimate.Nutrition{Per100g: map[string]float64{"protein": 20, "fat": 10, "carbs": 30, "fiber": 5}, Source: "test", SourceRef: i.ID, AsOf: "2026-12"}
		if err := storage.UpsertNutrition(e.ctx, e.db.W, storage.NutritionEntry{HouseholdID: e.hh, IngredientID: i.ID, Nutrition: n, UpdatedAt: e.clock.Now()}); err != nil {
			e.t.Fatal(err)
		}
	}
}

func TestNutritionTargetSettings(t *testing.T) {
	e := newCycleEnv(t, 2, false)
	owner, member := e.members[0], e.members[1]
	tg, version, err := e.svc.NutritionTarget(e.ctx, member, e.hh)
	if err != nil || version != 0 || !reflect.DeepEqual(tg, macros.Defaults()) || tg.Enabled {
		t.Fatalf("defaults: %+v %d %v", tg, version, err)
	}
	tg.Enabled = true
	if _, _, err := e.svc.SetNutritionTarget(e.ctx, member, e.hh, Precondition{Version: 0}, tg); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member changing the target: %v", err)
	}
	bad := tg
	bad.Protein, bad.DayTolerance = 40, 3
	var ve *ValidationError
	if _, _, err := e.svc.SetNutritionTarget(e.ctx, owner, e.hh, Precondition{Version: 0}, bad); !errors.As(err, &ve) || len(ve.Fields) < 3 {
		t.Fatalf("invalid target: %v", err)
	}
	if _, _, err := e.svc.SetNutritionTarget(e.ctx, owner, e.hh, Precondition{Missing: true}, tg); !errors.Is(err, ErrPreconditionNeeded) {
		t.Fatalf("missing precondition: %v", err)
	}
	got, version, err := e.svc.SetNutritionTarget(e.ctx, owner, e.hh, Precondition{Version: 0}, tg)
	if err != nil || version != 1 || !got.Enabled {
		t.Fatalf("save: %+v %d %v", got, version, err)
	}
	if _, _, err := e.svc.SetNutritionTarget(e.ctx, owner, e.hh, Precondition{Version: 0}, tg); !errors.Is(err, ErrVersionMismatch) {
		t.Fatalf("stale version: %v", err)
	}
	if e.audits("nutrition.target_changed") != 1 {
		t.Fatal("change not audited")
	}
}

func TestPlanNutrition(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.giveNutrition()
	e.publish()
	if v := e.plan(0); v.Nutrition != nil {
		t.Fatal("no evaluation while the target is off")
	}
	tg := macros.Defaults()
	tg.Enabled = true
	if _, _, err := e.svc.SetNutritionTarget(e.ctx, e.members[0], e.hh, Precondition{Any: true}, tg); err != nil {
		t.Fatal(err)
	}
	v := e.plan(0)
	n := v.Nutrition
	if n == nil || n.Result.Meals != 7 || n.Result.KnownMeals != 7 || n.Result.Week == nil {
		t.Fatalf("evaluation: %+v", n)
	}
	// Every ingredient has the same split: 80/290 protein, 90/290 fat, 120/290 carbs.
	w := n.Result.Week
	if w.Protein < 27.5 || w.Protein > 27.7 || w.Fat < 30.9 || w.Fat > 31.1 || !w.Within == (len(w.Issues) == 0) {
		t.Fatalf("week: %+v", w)
	}
	if want := []string{macros.ProteinHigh, macros.CarbsLow}; len(w.Issues) != 2 || w.Issues[0] != want[0] || w.Issues[1] != want[1] {
		t.Fatalf("issues: %v", w.Issues)
	}
	for _, d := range n.Result.Days {
		if d.Check == nil {
			t.Fatalf("day %d without check", d.Day)
		}
	}
	// The vegetarian starter recipes bring vegetables; the household has
	// no diet rule, so fish and meat goals are evaluated too.
	byGroup := map[string]macros.GroupResult{}
	for _, g := range n.Result.Groups {
		byGroup[g.Group] = g
	}
	if len(byGroup) != 4 || byGroup[macros.GroupVegetables].Days == 0 || byGroup[macros.GroupMeat].Days != 0 || !byGroup[macros.GroupMeat].Within {
		t.Fatalf("groups: %+v", n.Result.Groups)
	}
}

func TestPlanNutritionUnknown(t *testing.T) {
	e := newCycleEnv(t, 1, true)
	e.publish()
	tg := macros.Defaults()
	tg.Enabled = true
	if _, _, err := e.svc.SetNutritionTarget(e.ctx, e.members[0], e.hh, Precondition{Any: true}, tg); err != nil {
		t.Fatal(err)
	}
	// Remove the bundled instance data, so nothing is known.
	if _, err := e.db.W.ExecContext(e.ctx, `DELETE FROM ingredient_nutrition WHERE household_id = ''`); err != nil {
		t.Fatal(err)
	}
	n := e.plan(0).Nutrition
	if n == nil || n.Result.KnownMeals != 0 || n.Result.Week != nil {
		t.Fatalf("without data nothing is known: %+v", n)
	}
}

func TestNutritionFitInProposals(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.giveNutrition()
	tg := macros.Defaults()
	tg.Enabled = true
	if _, _, err := e.svc.SetNutritionTarget(e.ctx, e.members[0], e.hh, Precondition{Any: true}, tg); err != nil {
		t.Fatal(err)
	}
	e.tick(at(2026, 12, 6, 9, 0))
	found := false
	for _, class := range Classes {
		for _, p := range e.proposals(class) {
			var x Explanation
			if json.Unmarshal(p.Explanation, &x) == nil && x.Terms.Nutrition != nil {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("no proposal explains its nutrition fit")
	}
}
