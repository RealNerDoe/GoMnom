// SPDX-License-Identifier: MPL-2.0

package planner

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"testing"
)

// The default template (ADR 0006): batch Mon→Tue and Thu→Fri, single
// Wed, Sat and Sun.
func defaultSlots() []Slot {
	return []Slot{
		{Index: 0, Day: 0, Class: "batch", MealsCovered: 2},
		{Index: 1, Day: 2, Class: "single", MealsCovered: 1},
		{Index: 2, Day: 3, Class: "batch", MealsCovered: 2},
		{Index: 3, Day: 5, Class: "single", MealsCovered: 1},
		{Index: 4, Day: 6, Class: "single", MealsCovered: 1},
	}
}

func dishes() []Dish {
	return []Dish{
		{ID: "dal", Title: "Dal", Class: "batch", Devices: []string{"stove"}, ActiveMinutes: 15, ShelfLifeDays: 3},
		{ID: "lasagne", Title: "Lasagne", Class: "batch", Devices: []string{"oven"}, ActiveMinutes: 40, ShelfLifeDays: 2},
		{ID: "pasta", Title: "Pasta", Class: "single", Devices: []string{"stove"}, ActiveMinutes: 20},
		{ID: "curry", Title: "Curry", Class: "single", Devices: []string{"stove"}, ActiveMinutes: 30},
		{ID: "salad", Title: "Salad", Class: "single", ActiveMinutes: 10},
	}
}

func baseInput() Input {
	in := Input{Slots: defaultSlots(), Dishes: dishes(), Devices: []string{"stove", "oven"}, LeftoverCapDays: 2, RiceCapDays: 1}
	for d := range Days {
		in.Eaters[d] = 2
	}
	return in
}

func cookingOf(p Plan, dish string) Cooking {
	for _, c := range p.Cookings {
		if c.Dish.ID == dish {
			return c
		}
	}
	return Cooking{}
}

func TestPlanCoversEveryMealOnce(t *testing.T) {
	p, err := Place(baseInput())
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Meals) != 7 || len(p.Cookings) != 5 {
		t.Fatalf("meals %d, cookings %d", len(p.Meals), len(p.Cookings))
	}
	for d := range Days {
		if p.Meals[d].Day != d {
			t.Fatalf("day %d covered by %+v", d, p.Meals[d])
		}
	}
	// Four portions over two days are cooked once, and leftovers use exactly them.
	for _, c := range p.Cookings {
		used := 0
		for _, m := range p.Meals {
			if m.DishID == c.Dish.ID {
				used += m.Portions
			}
		}
		if used != c.Servings {
			t.Fatalf("%s: %d servings, %d eaten", c.Dish.ID, c.Servings, used)
		}
		if c.Slot.Class == "batch" && c.Servings != 4 {
			t.Fatalf("batch servings %d", c.Servings)
		}
	}
	if !p.Meals[1].Leftover || p.Meals[1].CookedOn != 0 {
		t.Fatalf("Tuesday eats Monday's batch: %+v", p.Meals[1])
	}
}

func TestDevicesPerDay(t *testing.T) {
	in := baseInput()
	in.Days[0].UnavailableDevices = []string{"oven"} // no oven on Mondays
	p, err := Place(in)
	if err != nil {
		t.Fatal(err)
	}
	if cookingOf(p, "lasagne").Slot.Day != 3 {
		t.Fatalf("lasagne must move to Thursday: %+v", cookingOf(p, "lasagne").Slot)
	}
	// No oven on both batch days: unsolvable, with a reason, never a swapped dish.
	in.Days[3].UnavailableDevices = []string{"oven"}
	_, err = Place(in)
	var u *UnsolvableError
	if !errors.As(err, &u) || u.Class != "batch" || len(u.Reasons) == 0 {
		t.Fatalf("unsolvable: %v", err)
	}
	// A device the household does not have at all.
	in = baseInput()
	in.Devices = []string{"stove"}
	if _, err := Place(in); !errors.As(err, &u) {
		t.Fatalf("missing oven: %v", err)
	}
}

func TestShelfLife(t *testing.T) {
	in := baseInput()
	in.Dishes[1].ShelfLifeDays = 0 // lasagne does not keep
	if _, err := Place(in); err == nil {
		t.Fatal("a dish that does not keep cannot cover two days")
	}
	// Rice keeps one day: fine for Mon→Tue, not for a three-day batch.
	in = baseInput()
	in.Dishes[0].ContainsRice = true
	p, err := Place(in)
	if err != nil {
		t.Fatal(err)
	}
	if hints := SafetyHints(cookingOf(p, "dal")); len(hints) != 4 || hints[3] != HintRice {
		t.Fatalf("rice hints: %v", hints)
	}
	// A three-day batch from Monday and a two-day one from Thursday.
	in.Slots = []Slot{{Index: 0, Day: 0, Class: "batch", MealsCovered: 3}, {Index: 1, Day: 3, Class: "batch", MealsCovered: 2},
		{Index: 2, Day: 5, Class: "single", MealsCovered: 1}, {Index: 3, Day: 6, Class: "single", MealsCovered: 1}}
	in.Dishes = in.Dishes[:4]
	p, err = Place(in)
	if err != nil {
		t.Fatal(err)
	}
	// Dal with rice cannot cover three days; lasagne (2 days, capped at 2) can.
	if cookingOf(p, "dal").Slot.MealsCovered != 2 || cookingOf(p, "lasagne").Slot.MealsCovered != 3 {
		t.Fatalf("shelf life placement: %+v", p.Cookings)
	}
	// Household cap of one day makes the three-day slot impossible.
	in.LeftoverCapDays = 1
	if _, err := Place(in); err == nil {
		t.Fatal("household cap ignored")
	}
}

func TestAbsencesReducePortions(t *testing.T) {
	in := baseInput()
	in.Eaters[1] = 1 // one person away on Tuesday
	in.Eaters[6] = 0 // nobody home on Sunday
	p, err := Place(in)
	if err != nil {
		t.Fatal(err)
	}
	monday := p.Cookings[0]
	if monday.Slot.Day != 0 || monday.Servings != 3 {
		t.Fatalf("Monday batch: %+v", monday)
	}
	found := false
	for _, w := range p.Warnings {
		if w.Code == "nobody-eats" && w.Day == 6 {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings: %+v", p.Warnings)
	}
}

func TestEffortPreferencesAndFixed(t *testing.T) {
	in := baseInput()
	in.Days[2].MaxActiveMinutes = 15 // busy Wednesday
	p, err := Place(in)
	if err != nil {
		t.Fatal(err)
	}
	if cookingOf(p, "salad").Slot.Day != 2 || p.Penalty != 0 {
		t.Fatalf("the quick salad belongs on Wednesday: %+v penalty %d", cookingOf(p, "salad").Slot, p.Penalty)
	}
	// An owner fixes the curry on Wednesday: allowed, with an effort warning.
	in.Fixed = map[int]string{1: "curry"}
	p, err = Place(in)
	if err != nil {
		t.Fatal(err)
	}
	if cookingOf(p, "curry").Slot.Day != 2 || p.Penalty != 15 {
		t.Fatalf("fixed: %+v penalty %d", cookingOf(p, "curry").Slot, p.Penalty)
	}
}

func TestTemplateAndMismatch(t *testing.T) {
	in := baseInput()
	in.Dishes = in.Dishes[:4]
	if _, err := Place(in); !errors.Is(err, ErrMismatch) {
		t.Fatalf("mismatch: %v", err)
	}
	in = baseInput()
	in.Slots[4].MealsCovered = 2 // Sunday into next week
	if _, err := Place(in); !errors.Is(err, ErrBadTemplate) {
		t.Fatalf("spill: %v", err)
	}
	in = baseInput()
	in.Slots[1].Day = 1 // Wednesday single moved onto Monday's batch leftovers
	if _, err := Place(in); !errors.Is(err, ErrBadTemplate) {
		t.Fatalf("overlap: %v", err)
	}
}

// Random plans: every solution respects the hard rules and is deterministic.
func TestPlaceProperties(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	devices := []string{"stove", "oven", "microwave"}
	for round := range 500 {
		in := baseInput()
		in.Devices = devices[:1+r.IntN(3)]
		for d := range Days {
			in.Eaters[d] = r.IntN(4)
			if r.IntN(4) == 0 {
				in.Days[d].UnavailableDevices = []string{devices[r.IntN(3)]}
			}
			if r.IntN(3) == 0 {
				in.Days[d].MaxActiveMinutes = 10 + r.IntN(30)
			}
		}
		for i := range in.Dishes {
			in.Dishes[i].Devices = []string{devices[r.IntN(3)]}
			in.Dishes[i].ShelfLifeDays = r.IntN(4)
			in.Dishes[i].ActiveMinutes = 5 + r.IntN(50)
			in.Dishes[i].ContainsRice = r.IntN(5) == 0
		}
		p, err := Place(in)
		var u *UnsolvableError
		if err != nil {
			if !errors.As(err, &u) {
				t.Fatalf("round %d: %v", round, err)
			}
			continue
		}
		ids := map[string]bool{}
		for _, c := range p.Cookings {
			ids[c.Dish.ID] = true
			if why := fits(c.Dish, c.Slot, in); why != "" {
				t.Fatalf("round %d: %s", round, why)
			}
		}
		if len(ids) != len(in.Dishes) {
			t.Fatalf("round %d: a winner is missing or doubled: %v", round, ids)
		}
		again, _ := Place(in)
		if fmt.Sprint(again.Cookings) != fmt.Sprint(p.Cookings) {
			t.Fatalf("round %d: not deterministic", round)
		}
	}
}
