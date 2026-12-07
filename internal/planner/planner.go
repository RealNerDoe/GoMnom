// SPDX-License-Identifier: MPL-2.0

// Package planner places the dishes chosen in a vote on the cooking slots
// of a week. Place is a pure function: it checks every assignment of
// dishes to slots of their class against the hard rules (appliances
// available on the cooking day, leftovers within their shelf life) and
// picks the one with the best score for the soft wishes (effort on busy
// days). It never swaps a winner for another dish; when no assignment
// satisfies the rules it says why.
//
// Portions follow the people who eat on a day, so absences reduce them.
// A batch slot cooks once for all the days it covers: its servings are
// the sum of those days' eaters, and the leftover meals use exactly that.
package planner

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Days of the week, Monday first.
const Days = 7

// Slot is a cooking event of the weekly template.
type Slot struct {
	Index        int    `json:"index"`
	Day          int    `json:"day"` // 0 = Monday … 6 = Sunday
	Class        string `json:"class"`
	MealsCovered int    `json:"mealsCovered"` // 1 for single; 2 or more for batch cooking
}

// Dish is a winner of the vote.
type Dish struct {
	ID            string   `json:"id"` // proposal ID
	RecipeID      string   `json:"recipeId"`
	Version       int      `json:"version"`
	Title         string   `json:"title"`
	Class         string   `json:"class"`
	Devices       []string `json:"devices"`
	ActiveMinutes int      `json:"activeMinutes"`
	ShelfLifeDays int      `json:"shelfLifeDays"` // days the dish keeps in the fridge
	ContainsRice  bool     `json:"containsRice"`  // cooked rice keeps one day at most
}

// DayRules are the household's wishes and limits for one weekday.
type DayRules struct {
	MaxActiveMinutes   int      // soft: 0 means no limit
	UnavailableDevices []string // hard: e.g. no oven on Mondays
}

// Input for Place.
type Input struct {
	Slots           []Slot
	Dishes          []Dish // all winners, both classes
	Devices         []string
	Days            [Days]DayRules
	Eaters          [Days]int      // people eating on each day (absences already subtracted)
	LeftoverCapDays int            // household cap for leftovers (default 2)
	RiceCapDays     int            // cap for dishes with rice (default 1)
	Fixed           map[int]string // slot index → dish ID chosen by an owner or admin
}

// Cooking is one cooking event.
type Cooking struct {
	Slot     Slot  `json:"slot"`
	Dish     Dish  `json:"dish"`
	Servings int   `json:"servings"` // sum of eaters over the covered days
	Covers   []int `json:"covers"`   // days eaten from this cooking (first = cooking day)
}

// Meal is what is eaten on a day.
type Meal struct {
	Day      int    `json:"day"`
	DishID   string `json:"dishId"`
	Title    string `json:"title"`
	Leftover bool   `json:"leftover"` // cooked on CookedOn
	CookedOn int    `json:"cookedOn"`
	Portions int    `json:"portions"`
}

// Warning is a hint about the plan; it does not make it invalid.
type Warning struct {
	Code   string `json:"code"` // effort, nobody-eats, rice
	Day    int    `json:"day"`
	DishID string `json:"dishId"`
}

// Plan is a placed week.
type Plan struct {
	Cookings []Cooking `json:"cookings"`
	Meals    []Meal    `json:"meals"`   // in day order
	Penalty  int       `json:"penalty"` // soft-rule penalty of the chosen assignment (lower is better)
	Warnings []Warning `json:"warnings"`
}

// Errors.
var (
	ErrBadTemplate = errors.New("invalid slot template")
	ErrMismatch    = errors.New("number of dishes does not match the slots")
)

// UnsolvableError explains why no assignment satisfies the hard rules.
type UnsolvableError struct {
	Class   string
	Reasons []string // e.g. "Lasagne: oven not available on monday"
}

func (e *UnsolvableError) Error() string {
	return fmt.Sprintf("no valid plan for %s dishes: %s", e.Class, strings.Join(e.Reasons, "; "))
}

var weekday = [Days]string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

// WeekdayName returns the lower-case English name of day 0…6.
func WeekdayName(day int) string { return weekday[day] }

// WeekdayIndex is the inverse of WeekdayName (-1 if unknown).
func WeekdayIndex(name string) int { return slices.Index(weekday[:], name) }

func checkTemplate(slots []Slot) error {
	covered := [Days]bool{}
	for _, s := range slots {
		if s.Day < 0 || s.Day >= Days || s.MealsCovered < 1 {
			return fmt.Errorf("%w: slot %d", ErrBadTemplate, s.Index)
		}
		if s.Day+s.MealsCovered > Days {
			return fmt.Errorf("%w: slot on %s covers days of the next week", ErrBadTemplate, weekday[s.Day])
		}
		for d := s.Day; d < s.Day+s.MealsCovered; d++ {
			if covered[d] {
				return fmt.Errorf("%w: %s is covered twice", ErrBadTemplate, weekday[d])
			}
			covered[d] = true
		}
	}
	return nil
}

// shelfCap is the number of days a dish may be kept as leftovers.
func shelfCap(d Dish, in Input) int {
	c := d.ShelfLifeDays
	if in.LeftoverCapDays > 0 {
		c = min(c, in.LeftoverCapDays)
	}
	if d.ContainsRice && in.RiceCapDays > 0 {
		c = min(c, in.RiceCapDays)
	}
	return c
}

// fits checks the hard rules for dish d in slot s; "" means it fits.
func fits(d Dish, s Slot, in Input) string {
	for _, dev := range d.Devices {
		if !slices.Contains(in.Devices, dev) {
			return fmt.Sprintf("%s: the household has no %s", d.Title, dev)
		}
		if slices.Contains(in.Days[s.Day].UnavailableDevices, dev) {
			return fmt.Sprintf("%s: %s not available on %s", d.Title, dev, weekday[s.Day])
		}
	}
	if need := s.MealsCovered - 1; need > shelfCap(d, in) {
		return fmt.Sprintf("%s: keeps %d day(s), %s needs %d", d.Title, shelfCap(d, in), weekday[s.Day], need)
	}
	return ""
}

func penalty(d Dish, s Slot, in Input) int {
	if limit := in.Days[s.Day].MaxActiveMinutes; limit > 0 && d.ActiveMinutes > limit {
		return d.ActiveMinutes - limit
	}
	return 0
}

// Place assigns the dishes to the slots.
func Place(in Input) (Plan, error) {
	if err := checkTemplate(in.Slots); err != nil {
		return Plan{}, err
	}
	var plan Plan
	for _, class := range []string{"single", "batch"} {
		var slots []Slot
		for _, s := range in.Slots {
			if s.Class == class {
				slots = append(slots, s)
			}
		}
		var dishes []Dish
		for _, d := range in.Dishes {
			if d.Class == class {
				dishes = append(dishes, d)
			}
		}
		if len(slots) != len(dishes) {
			return Plan{}, fmt.Errorf("%w: %d %s slots, %d dishes", ErrMismatch, len(slots), class, len(dishes))
		}
		best, bestPenalty, reasons := assign(slots, dishes, in)
		if best == nil {
			return Plan{}, &UnsolvableError{Class: class, Reasons: reasons}
		}
		plan.Penalty += bestPenalty
		for i, s := range slots {
			d := dishes[best[i]]
			c := Cooking{Slot: s, Dish: d}
			for day := s.Day; day < s.Day+s.MealsCovered; day++ {
				c.Covers = append(c.Covers, day)
				c.Servings += in.Eaters[day]
				plan.Meals = append(plan.Meals, Meal{Day: day, DishID: d.ID, Title: d.Title, Leftover: day != s.Day, CookedOn: s.Day, Portions: in.Eaters[day]})
			}
			plan.Cookings = append(plan.Cookings, c)
			if c.Servings == 0 {
				plan.Warnings = append(plan.Warnings, Warning{Code: "nobody-eats", Day: s.Day, DishID: d.ID})
			}
			if penalty(d, s, in) > 0 {
				plan.Warnings = append(plan.Warnings, Warning{Code: "effort", Day: s.Day, DishID: d.ID})
			}
			if d.ContainsRice && s.MealsCovered > 1 {
				plan.Warnings = append(plan.Warnings, Warning{Code: "rice", Day: s.Day, DishID: d.ID})
			}
		}
	}
	slices.SortStableFunc(plan.Cookings, func(a, b Cooking) int { return a.Slot.Day - b.Slot.Day })
	slices.SortStableFunc(plan.Meals, func(a, b Meal) int { return a.Day - b.Day })
	return plan, nil
}

// assign tries every permutation (classes have at most seven slots) and
// returns the dish index per slot with the lowest penalty; the first one
// found wins ties, so the result is deterministic.
func assign(slots []Slot, dishes []Dish, in Input) ([]int, int, []string) {
	n := len(slots)
	perm := make([]int, n)
	used := make([]bool, n)
	var best []int
	bestPenalty := 0
	reasonSet := map[string]bool{}
	var rec func(i, pen int)
	rec = func(i, pen int) {
		if best != nil && pen >= bestPenalty {
			return
		}
		if i == n {
			best = slices.Clone(perm)
			bestPenalty = pen
			return
		}
		for j := range dishes {
			if used[j] {
				continue
			}
			if fixed, ok := in.Fixed[slots[i].Index]; ok && fixed != dishes[j].ID {
				continue
			}
			if why := fits(dishes[j], slots[i], in); why != "" {
				reasonSet[why] = true
				continue
			}
			used[j], perm[i] = true, j
			rec(i+1, pen+penalty(dishes[j], slots[i], in))
			used[j] = false
		}
	}
	rec(0, 0)
	var reasons []string
	for r := range reasonSet {
		reasons = append(reasons, r)
	}
	slices.Sort(reasons)
	if len(reasons) == 0 && best == nil {
		reasons = []string{"the fixed assignment does not fit"}
	}
	return best, bestPenalty, reasons
}

// SafetyHint codes for leftovers.
const (
	HintCoolQuickly = "cool-quickly"      // into the fridge within two hours
	HintReheat      = "reheat-thoroughly" // until steaming hot throughout
	HintRice        = "rice-one-day"      // cooked rice: cool fast, eat the next day
	HintEatWithin   = "eat-within"        // eat within the shelf life
)

// SafetyHints returns the food safety hints for a cooking event.
func SafetyHints(c Cooking) []string {
	if len(c.Covers) < 2 {
		return nil
	}
	hints := []string{HintCoolQuickly, HintReheat, HintEatWithin}
	if c.Dish.ContainsRice {
		hints = append(hints, HintRice)
	}
	return hints
}
