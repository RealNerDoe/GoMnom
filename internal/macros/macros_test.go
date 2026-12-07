// SPDX-License-Identifier: MPL-2.0

package macros

import (
	"math"
	"slices"
	"testing"
)

// portion builds amounts with the given energy split of 1000 kcal and
// grams of fiber, salt and sugar.
func portion(protein, fat, carbs, fiber, salt, sugar float64) Amounts {
	return Amounts{Protein: protein * 10 / 4, Fat: fat * 10 / 9, Carbs: carbs * 10 / 4, Fiber: fiber, Salt: salt, Sugar: sugar,
		FiberKnown: true, SaltKnown: true, SugarKnown: true}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func fields(ps []Problem) []string {
	out := []string{}
	for _, p := range ps {
		out = append(out, p.Field)
	}
	return out
}

func TestValidate(t *testing.T) {
	if p := Defaults().Validate(); len(p) != 0 {
		t.Fatalf("defaults: %v", p)
	}
	bad := Defaults()
	bad.Protein, bad.Fat, bad.Carbs = 30, 30, 30
	bad.FiberPerPortion, bad.SaltMaxPerPortion = -1, 21
	bad.WeekTolerance, bad.DayTolerance = 10, 5
	bad.GroupGoals = map[string]GroupGoal{GroupFish: {MinDays: 3, MaxDays: 2}, "sweets": {MaxDays: 1}, GroupMeat: {MaxDays: 8}}
	got := fields(bad.Validate())
	for _, f := range []string{"/carbs", "/preset", "/fiberPerPortion", "/saltMaxPerPortion", "/dayTolerance",
		"/groupGoals/fish", "/groupGoals/sweets", "/groupGoals/meat"} {
		if !slices.Contains(got, f) {
			t.Errorf("missing problem for %s in %v", f, got)
		}
	}
	custom := Defaults()
	custom.Preset, custom.Protein, custom.Fat, custom.Carbs = PresetCustom, 25, 35, 40
	custom.WeekTolerance, custom.DayTolerance, custom.SugarMaxPerPortion = 0, 25, 0
	if p := custom.Validate(); len(p) != 0 {
		t.Fatalf("custom: %v", p)
	}
}

func TestCompare(t *testing.T) {
	tg := Defaults()
	a := portion(26, 30, 44, 8, 2.5, 10)
	s, ok := SharesOf(a)
	if !ok || !near(s.Protein, 26) || !near(s.Fat, 30) || !near(s.Carbs, 44) {
		t.Fatalf("shares: %+v", s)
	}
	c := tg.Compare(s, PerPortionOf(a, 1), 5)
	if c.Within || !slices.Equal(c.Issues, []string{ProteinHigh, CarbsLow, FiberLow, SaltHigh}) {
		t.Fatalf("compare ±5: %+v", c.Issues)
	}
	if c := tg.Compare(s, PerPortionOf(a, 1), 10); !slices.Equal(c.Issues, []string{FiberLow, SaltHigh}) {
		t.Fatalf("compare ±10: %+v", c.Issues)
	}
	// Exactly at the edges is within.
	a = portion(25, 30, 45, 10, 2, 15)
	s, _ = SharesOf(a)
	if c := tg.Compare(s, PerPortionOf(a, 1), 5); !c.Within {
		t.Fatalf("edge: %+v", c.Issues)
	}
	// Unknown fiber, salt and sugar are no violation.
	a = Amounts{Protein: 50, Fat: 33.3, Carbs: 125}
	s, _ = SharesOf(a)
	if c := tg.Compare(s, PerPortionOf(a, 1), 5); !c.Within || c.Fiber != nil || c.Salt != nil {
		t.Fatalf("unknown: %+v", c)
	}
	if _, ok := SharesOf(Amounts{}); ok {
		t.Fatal("no energy must have no shares")
	}
}

func TestFit(t *testing.T) {
	tg := Defaults()
	veg := map[string]bool{GroupVegetables: true}
	if f, ok := tg.Fit(portion(20, 30, 50, 10, 1, 5), veg, nil); !ok || !near(f, 1) {
		t.Fatalf("exact: %v", f)
	}
	// 10 pp moved from carbs to fat: 1 - 10/40.
	if f, _ := tg.Fit(portion(20, 40, 40, 12, 1, 5), veg, nil); !near(f, 0.75) {
		t.Fatalf("off by 10: %v", f)
	}
	if f, _ := tg.Fit(portion(10, 70, 20, 12, 1, 5), veg, nil); f != 0 {
		t.Fatalf("far off: %v", f)
	}
	// No fiber halves the fit; twice the salt costs a quarter.
	if f, _ := tg.Fit(portion(20, 30, 50, 0, 1, 5), veg, nil); !near(f, 0.5) {
		t.Fatalf("no fiber: %v", f)
	}
	if f, _ := tg.Fit(portion(20, 30, 50, 10, 4, 5), veg, nil); !near(f, 0.75) {
		t.Fatalf("salt: %v", f)
	}
	// Without vegetables a quarter less, unless the goal is off.
	if f, _ := tg.Fit(portion(20, 30, 50, 10, 1, 5), nil, nil); !near(f, 0.75) {
		t.Fatalf("no vegetables: %v", f)
	}
	if f, _ := tg.Fit(portion(20, 30, 50, 10, 1, 5), nil, map[string]bool{GroupVegetables: true}); !near(f, 1) {
		t.Fatalf("hidden vegetables: %v", f)
	}
	if _, ok := tg.Fit(Amounts{}, veg, nil); ok {
		t.Fatal("unknown must not fit")
	}
}

func TestEvaluate(t *testing.T) {
	tg := Defaults()
	pasta := portion(12, 25, 63, 8, 1.5, 6) // carb-heavy
	steak := portion(40, 45, 15, 4, 2.5, 2) // protein- and fat-heavy
	bowl := portion(20, 30, 50, 18, 1, 8)
	veg := map[string]bool{GroupVegetables: true}
	vegLegumes := map[string]bool{GroupVegetables: true, GroupLegumes: true}
	meat := map[string]bool{GroupMeat: true}
	meals := []Meal{
		{Day: 0, Portions: 2, PerServing: &pasta, Groups: veg},
		{Day: 1, Portions: 2, PerServing: &steak, Groups: meat},
		{Day: 2, Portions: 2, PerServing: &bowl, Groups: vegLegumes},
		{Day: 3, Portions: 2, PerServing: &bowl, Groups: vegLegumes}, // leftover
		{Day: 4, Portions: 2, PerServing: nil, Groups: veg},          // unknown nutrition
		{Day: 5, Portions: 0, PerServing: &steak, Groups: meat},      // nobody eats
	}
	r := tg.Evaluate(meals, 7, nil)
	if r.Meals != 5 || r.KnownMeals != 4 {
		t.Fatalf("coverage: %d/%d", r.KnownMeals, r.Meals)
	}
	if r.Days[0].Check == nil || r.Days[0].Check.Within || r.Days[2].Check == nil || !r.Days[2].Check.Within {
		t.Fatalf("days: %+v %+v", r.Days[0].Check, r.Days[2].Check)
	}
	if r.Days[1].Check == nil || !slices.Contains(r.Days[1].Check.Issues, SaltHigh) {
		t.Fatalf("salty day: %+v", r.Days[1].Check)
	}
	if r.Days[4].Check != nil || r.Days[5].Check != nil || r.Days[6].Check != nil {
		t.Fatal("unknown, empty and skipped days must have no check")
	}
	// The week averages by energy (all portions are 1000 kcal) and per portion.
	w := r.Week
	if w == nil || !near(w.Protein, (12+40+20+20)/4.0) || !near(w.Carbs, (63+15+50+50)/4.0) || !near(*w.Fiber, 12) {
		t.Fatalf("week: %+v", w)
	}
	// Fat 32.5 is within ±5, carbs 44.5 are not; fiber 12 g ≥ 10, salt 1.5 g ≤ 2.
	if !slices.Equal(w.Issues, []string{CarbsLow}) {
		t.Fatalf("week issues: %+v", w.Issues)
	}
	// Five days with a meal: vegetables on 4 of them, legumes on 2, no fish, meat once.
	want := []GroupResult{
		{Group: GroupVegetables, Days: 4, MinDays: 5, Within: false},
		{Group: GroupLegumes, Days: 2, MinDays: 1, Within: true},
		{Group: GroupFish, Days: 0, MinDays: 1, Within: false},
		{Group: GroupMeat, Days: 1, MaxDays: 2, Within: true},
	}
	if !slices.Equal(r.Groups, want) {
		t.Fatalf("groups: %+v", r.Groups)
	}
	// A vegetarian household is not asked for fish or about meat.
	r = tg.Evaluate(meals, 7, HiddenGroups([]string{"vegetarian"}))
	if len(r.Groups) != 2 || r.Groups[1].Group != GroupLegumes {
		t.Fatalf("vegetarian groups: %+v", r.Groups)
	}
	if r := tg.Evaluate([]Meal{{Day: 0, Portions: 1}}, 7, nil); r.Week != nil {
		t.Fatal("a week without known meals has no check")
	}
}

func TestGroups(t *testing.T) {
	if GroupOf("broccoli") != GroupVegetables || GroupOf("potato") != "" || GroupOf("red_lentils") != GroupLegumes || GroupOf("bacon") != GroupMeat {
		t.Fatal("built-in groups")
	}
	g := DishGroups(map[string]float64{GroupVegetables: 80, GroupLegumes: 39, GroupMeat: 30})
	if !g[GroupVegetables] || g[GroupLegumes] || !g[GroupMeat] {
		t.Fatalf("thresholds: %v", g)
	}
	if h := HiddenGroups([]string{"pescatarian"}); !h[GroupMeat] || h[GroupFish] {
		t.Fatalf("pescatarian: %v", h)
	}
}
