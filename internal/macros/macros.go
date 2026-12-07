// SPDX-License-Identifier: MPL-2.0

// Package macros compares the energy split of planned meals with a
// household's target: protein, fat and carbohydrates as shares of the
// energy they supply (4, 9 and 4 kcal per gram), fiber as a minimum
// density in grams per 1000 kcal. Shares are portion-independent, so the
// target is the household's, not a member's. Everything here is an
// estimate and only ever a hint: the planner never swaps a dish for it.
package macros

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// kcal per gram.
const (
	kcalProtein = 4.0
	kcalFat     = 9.0
	kcalCarbs   = 4.0
)

// Presets of the energy split (protein, fat, carbs in percent).
var Presets = map[string][3]int{
	"balanced": {20, 30, 50}, // based on DGE/EFSA reference values
	"protein":  {30, 30, 40},
	"lowcarb":  {25, 45, 30},
}

// PresetCustom marks a split that is not one of the presets.
const PresetCustom = "custom"

// Tolerance bounds in percentage points.
const MaxTolerance = 25

// Target is a household's goal for the planned meals.
type Target struct {
	Enabled bool   `json:"enabled"`
	Preset  string `json:"preset"`
	Protein int    `json:"protein"` // percent of energy
	Fat     int    `json:"fat"`
	Carbs   int    `json:"carbs"`
	// Tolerances in percentage points, not relative: 5 around 20 % is 15–25 %.
	WeekTolerance int `json:"weekTolerance"`
	DayTolerance  int `json:"dayTolerance"`
	// Per portion of a planned meal, in grams; 0 turns a check off. Fiber
	// is an absolute amount, not a density per kcal: the daily reference
	// (30 g) does not shrink with a smaller energy intake.
	FiberPerPortion    float64 `json:"fiberPerPortion"`
	SaltMaxPerPortion  float64 `json:"saltMaxPerPortion"`
	SugarMaxPerPortion float64 `json:"sugarMaxPerPortion"`
	// GroupGoals bound the days per week with vegetables, legumes, fish and meat.
	GroupGoals map[string]GroupGoal `json:"groupGoals"`
}

// Defaults: off; balanced split ±5 pp a week, ±10 pp a day; per portion
// at least 10 g fiber (a third of 30 g a day), at most 2 g salt (a third
// of 6 g) and 15 g sugar; food group goals as in DefaultGroupGoals.
func Defaults() Target {
	return Target{Preset: "balanced", Protein: 20, Fat: 30, Carbs: 50, WeekTolerance: 5, DayTolerance: 10,
		FiberPerPortion: 10, SaltMaxPerPortion: 2, SugarMaxPerPortion: 15, GroupGoals: DefaultGroupGoals()}
}

// Problem is a validation failure of a field (JSON pointer).
type Problem struct {
	Field   string
	Message string
}

// Validate checks a target.
func (t Target) Validate() []Problem {
	var out []Problem
	for field, v := range map[string]int{"/protein": t.Protein, "/fat": t.Fat, "/carbs": t.Carbs} {
		if v < 5 || v > 80 {
			out = append(out, Problem{field, "must be between 5 and 80"})
		}
	}
	if t.Protein+t.Fat+t.Carbs != 100 {
		out = append(out, Problem{"/carbs", "protein, fat and carbs must add up to 100"})
	}
	if p, ok := Presets[t.Preset]; ok {
		if p != [3]int{t.Protein, t.Fat, t.Carbs} {
			out = append(out, Problem{"/preset", "does not match the split; use custom"})
		}
	} else if t.Preset != PresetCustom {
		out = append(out, Problem{"/preset", "must be balanced, protein, lowcarb or custom"})
	}
	for _, x := range []struct {
		field  string
		v, max float64
	}{{"/fiberPerPortion", t.FiberPerPortion, 40}, {"/saltMaxPerPortion", t.SaltMaxPerPortion, 20}, {"/sugarMaxPerPortion", t.SugarMaxPerPortion, 100}} {
		if x.v < 0 || x.v > x.max || math.IsNaN(x.v) {
			out = append(out, Problem{x.field, fmt.Sprintf("must be between 0 and %g", x.max)})
		}
	}
	if t.WeekTolerance < 0 || t.WeekTolerance > MaxTolerance {
		out = append(out, Problem{"/weekTolerance", "must be between 0 and 25"})
	}
	if t.DayTolerance < 0 || t.DayTolerance > MaxTolerance {
		out = append(out, Problem{"/dayTolerance", "must be between 0 and 25"})
	} else if t.DayTolerance < t.WeekTolerance {
		out = append(out, Problem{"/dayTolerance", "must be at least the weekly tolerance"})
	}
	for g, goal := range t.GroupGoals {
		field := "/groupGoals/" + g
		switch {
		case !slices.Contains(Groups, g):
			out = append(out, Problem{field, "unknown food group"})
		case goal.MinDays < 0 || goal.MinDays > 7 || goal.MaxDays < 0 || goal.MaxDays > 7:
			out = append(out, Problem{field, "days must be between 0 and 7"})
		case goal.MaxDays > 0 && goal.MinDays > goal.MaxDays:
			out = append(out, Problem{field, "minDays must not exceed maxDays"})
		}
	}
	slices.SortFunc(out, func(a, b Problem) int { return strings.Compare(a.Field, b.Field) })
	return out
}

// Amounts are grams of a portion or a sum of portions. Fiber, salt and
// sugar can be unknown while the macros are known.
type Amounts struct {
	Protein, Fat, Carbs float64
	Fiber, Salt, Sugar  float64
	FiberKnown          bool
	SaltKnown           bool
	SugarKnown          bool
}

// Plus adds b scaled by factor.
func (a Amounts) Plus(b Amounts, factor float64) Amounts {
	return Amounts{Protein: a.Protein + b.Protein*factor, Fat: a.Fat + b.Fat*factor, Carbs: a.Carbs + b.Carbs*factor,
		Fiber: a.Fiber + b.Fiber*factor, Salt: a.Salt + b.Salt*factor, Sugar: a.Sugar + b.Sugar*factor,
		FiberKnown: a.FiberKnown && b.FiberKnown, SaltKnown: a.SaltKnown && b.SaltKnown, SugarKnown: a.SugarKnown && b.SugarKnown}
}

// Energy is the kcal from protein, fat and carbs. It is computed from
// the macros, not the stated kcal, so the shares add up to 100.
func (a Amounts) Energy() float64 {
	return a.Protein*kcalProtein + a.Fat*kcalFat + a.Carbs*kcalCarbs
}

// Shares are percentages of the energy.
type Shares struct {
	Protein, Fat, Carbs float64
}

// SharesOf returns the split of a; false if a has no energy.
func SharesOf(a Amounts) (Shares, bool) {
	e := a.Energy()
	if e <= 0 {
		return Shares{}, false
	}
	return Shares{Protein: a.Protein * kcalProtein * 100 / e, Fat: a.Fat * kcalFat * 100 / e, Carbs: a.Carbs * kcalCarbs * 100 / e}, true
}

// PerPortion are grams per portion; nil if unknown.
type PerPortion struct {
	Fiber, Salt, Sugar *float64
}

// PerPortionOf divides a sum of n portions.
func PerPortionOf(a Amounts, n float64) PerPortion {
	var p PerPortion
	if n <= 0 {
		return p
	}
	div := func(v float64, known bool) *float64 {
		if !known {
			return nil
		}
		x := v / n
		return &x
	}
	return PerPortion{Fiber: div(a.Fiber, a.FiberKnown), Salt: div(a.Salt, a.SaltKnown), Sugar: div(a.Sugar, a.SugarKnown)}
}

// Issues of a check.
const (
	ProteinLow  = "protein-low"
	ProteinHigh = "protein-high"
	FatLow      = "fat-low"
	FatHigh     = "fat-high"
	CarbsLow    = "carbs-low"
	CarbsHigh   = "carbs-high"
	FiberLow    = "fiber-low"
	SaltHigh    = "salt-high"
	SugarHigh   = "sugar-high"
)

// Check is a split and the per-portion amounts compared with the target.
type Check struct {
	Shares
	PerPortion
	Within bool     // no issues
	Issues []string // in the order protein, fat, carbs, fiber, salt, sugar
}

// Compare checks s and p against the target with a tolerance in
// percentage points. Unknown amounts are no violation.
func (t Target) Compare(s Shares, p PerPortion, tolerance int) Check {
	c := Check{Shares: s, PerPortion: p, Issues: []string{}}
	tol := float64(tolerance)
	for _, x := range []struct {
		actual    float64
		target    int
		low, high string
	}{{s.Protein, t.Protein, ProteinLow, ProteinHigh}, {s.Fat, t.Fat, FatLow, FatHigh}, {s.Carbs, t.Carbs, CarbsLow, CarbsHigh}} {
		// Rounded to 0.1 pp, so a split shown as 25.0 % is not "too high" for 20 ± 5.
		d := math.Round((x.actual-float64(x.target))*10) / 10
		switch {
		case d < -tol:
			c.Issues = append(c.Issues, x.low)
		case d > tol:
			c.Issues = append(c.Issues, x.high)
		}
	}
	if t.FiberPerPortion > 0 && p.Fiber != nil && *p.Fiber < t.FiberPerPortion {
		c.Issues = append(c.Issues, FiberLow)
	}
	if t.SaltMaxPerPortion > 0 && p.Salt != nil && *p.Salt > t.SaltMaxPerPortion {
		c.Issues = append(c.Issues, SaltHigh)
	}
	if t.SugarMaxPerPortion > 0 && p.Sugar != nil && *p.Sugar > t.SugarMaxPerPortion {
		c.Issues = append(c.Issues, SugarHigh)
	}
	c.Within = len(c.Issues) == 0
	return c
}

// fitScale is the deviation (in percentage points moved between the
// three shares) at which a recipe no longer fits at all.
const fitScale = 40.0

// Fit rates how well one portion matches the target, from 0 (far off) to
// 1 (exact). It starts from the share of energy that would have to move
// between protein, fat and carbs, scaled by fitScale; too little fiber,
// too much salt or sugar and a missing vegetable portion (while that goal
// is on) each lower it by up to half. ok is false if the split is unknown.
func (t Target) Fit(a Amounts, groups map[string]bool, hidden map[string]bool) (fit float64, ok bool) {
	s, ok := SharesOf(a)
	if !ok {
		return 0, false
	}
	moved := (math.Abs(s.Protein-float64(t.Protein)) + math.Abs(s.Fat-float64(t.Fat)) + math.Abs(s.Carbs-float64(t.Carbs))) / 2
	fit = max(0, 1-moved/fitScale)
	if t.FiberPerPortion > 0 && a.FiberKnown {
		fit *= 0.5 + 0.5*min(1, a.Fiber/t.FiberPerPortion)
	}
	if t.SaltMaxPerPortion > 0 && a.SaltKnown && a.Salt > t.SaltMaxPerPortion {
		fit *= 0.5 + 0.5*t.SaltMaxPerPortion/a.Salt
	}
	if t.SugarMaxPerPortion > 0 && a.SugarKnown && a.Sugar > t.SugarMaxPerPortion {
		fit *= 0.5 + 0.5*t.SugarMaxPerPortion/a.Sugar
	}
	if t.GroupGoals[GroupVegetables].MinDays > 0 && !hidden[GroupVegetables] && !groups[GroupVegetables] {
		fit *= 0.75
	}
	return fit, true
}

// Meal is a planned meal: the eaten portions of a dish on a day.
type Meal struct {
	Day        int
	Portions   int
	PerServing *Amounts        // nil if the dish's nutrition is unknown
	Groups     map[string]bool // food groups a serving counts for
}

// DayResult is the check of a day; Check is nil if nothing is eaten or a
// dish of the day is unknown.
type DayResult struct {
	Day   int
	Check *Check
}

// WeekResult is the check of a week. The week sums the grams of all
// eaten portions, leftovers included, of the meals that are known; the
// coverage says how many that are. Food groups count days.
type WeekResult struct {
	Week       *Check // nil if no meal is known
	Days       []DayResult
	Groups     []GroupResult
	KnownMeals int
	Meals      int
}

// HiddenGroups are the groups a household's diet rules out anyway.
func HiddenGroups(dietTags []string) map[string]bool {
	out := map[string]bool{}
	for _, d := range dietTags {
		switch d {
		case "vegetarian", "vegan":
			out[GroupFish], out[GroupMeat] = true, true
		case "pescatarian":
			out[GroupMeat] = true
		}
	}
	return out
}

// Evaluate checks the meals of a week (days 0..days-1).
func (t Target) Evaluate(meals []Meal, days int, hidden map[string]bool) WeekResult {
	out := WeekResult{Days: make([]DayResult, days)}
	known := func() Amounts { return Amounts{FiberKnown: true, SaltKnown: true, SugarKnown: true} }
	week := known()
	weekPortions := 0.0
	dayAmounts := make([]Amounts, days)
	dayPortions := make([]float64, days)
	dayMeals := make([]int, days)
	dayUnknown := make([]bool, days)
	dayGroups := make([]map[string]bool, days)
	for i := range dayAmounts {
		dayAmounts[i] = known()
		dayGroups[i] = map[string]bool{}
	}
	for _, m := range meals {
		if m.Portions <= 0 || m.Day < 0 || m.Day >= days {
			continue
		}
		out.Meals++
		dayMeals[m.Day]++
		for g, has := range m.Groups {
			if has {
				dayGroups[m.Day][g] = true
			}
		}
		if m.PerServing == nil {
			dayUnknown[m.Day] = true
			continue
		}
		out.KnownMeals++
		p := float64(m.Portions)
		week = week.Plus(*m.PerServing, p)
		weekPortions += p
		dayAmounts[m.Day] = dayAmounts[m.Day].Plus(*m.PerServing, p)
		dayPortions[m.Day] += p
	}
	mealDays := 0
	for d := range days {
		out.Days[d].Day = d
		if dayMeals[d] == 0 {
			continue
		}
		mealDays++
		if dayUnknown[d] {
			continue
		}
		if s, ok := SharesOf(dayAmounts[d]); ok {
			c := t.Compare(s, PerPortionOf(dayAmounts[d], dayPortions[d]), t.DayTolerance)
			out.Days[d].Check = &c
		}
	}
	if out.KnownMeals > 0 {
		if s, ok := SharesOf(week); ok {
			c := t.Compare(s, PerPortionOf(week, weekPortions), t.WeekTolerance)
			out.Week = &c
		}
	}
	out.Groups = []GroupResult{}
	for _, g := range Groups {
		goal, ok := t.GroupGoals[g]
		if !ok || hidden[g] || goal.MinDays == 0 && goal.MaxDays == 0 {
			continue
		}
		r := GroupResult{Group: g, MinDays: min(goal.MinDays, mealDays), MaxDays: goal.MaxDays}
		for d := range days {
			if dayGroups[d][g] {
				r.Days++
			}
		}
		r.Within = r.Days >= r.MinDays && (r.MaxDays == 0 || r.Days <= r.MaxDays)
		out.Groups = append(out.Groups, r)
	}
	return out
}
