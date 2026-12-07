// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/cycle"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/planner"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// AttentionPlanUnsolvable: the winners cannot be placed on the slots
// (appliances, shelf life); a winner is never swapped silently.
const AttentionPlanUnsolvable = "plan-unsolvable"

// Plan change reasons.
const (
	PlanPublished = "published"
	PlanAbsence   = "absence"
	PlanChange    = "change"
	PlanOverride  = "override"
)

// How far ahead absences can be entered.
const maxAbsenceDaysAhead = 90

// riceIngredients are cooked rice for the food-safety cap.
var riceIngredients = []string{"rice", "risotto_rice"}

// StoredPlan is the JSON of a meal plan version.
type StoredPlan struct {
	Week     string                 `json:"week"`
	Dates    [planner.Days]string   `json:"dates"`  // ISO dates Monday … Sunday
	Eaters   [planner.Days]int      `json:"eaters"` // people eating per day
	Cookings []planner.Cooking      `json:"cookings"`
	Meals    []planner.Meal         `json:"meals"`
	Warnings []planner.Warning      `json:"warnings"`
	Penalty  int                    `json:"penalty"`
	Hints    map[string][]string    `json:"hints"`    // dish ID → food safety hints
	Absent   [planner.Days][]string `json:"absent"`   // user IDs per day
	Fixed    map[int]string         `json:"fixed"`    // slot index → dish ID set by a person
	Settings CycleSettings          `json:"settings"` // the cycle's slots
}

// PlanView is a plan version with the list of all versions.
type PlanView struct {
	Plan      storage.MealPlan
	Content   StoredPlan
	Versions  []storage.MealPlan
	Nutrition *PlanNutrition // nil if the household's target is off
}

// winnersOf returns the final winners per class of a decided cycle.
func (s *Service) winnersOf(ctx context.Context, q storage.Querier, cycleID string) (map[string][]string, error) {
	out := map[string][]string{}
	for _, class := range Classes {
		d, err := s.latestDecision(ctx, q, cycleID, class)
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[class] = d.Winners
	}
	return out, nil
}

// planInput collects what the planner needs for a cycle.
func (s *Service) planInput(ctx context.Context, q storage.Querier, c storage.Cycle, settings CycleSettings, winners map[string][]string, fixed map[int]string) (planner.Input, StoredPlan, error) {
	var in planner.Input
	var sp StoredPlan
	h, loc, err := s.loadHousehold(ctx, q, c.HouseholdID)
	if err != nil {
		return in, sp, err
	}
	week, err := cycle.ParseWeek(c.Week)
	if err != nil {
		return in, sp, err
	}
	monday := week.Start(loc)
	sp.Week, sp.Settings, sp.Fixed = c.Week, settings, fixed
	for d := range planner.Days {
		sp.Dates[d] = monday.AddDate(0, 0, d).Format(time.DateOnly)
	}
	members, err := storage.ListMembers(ctx, q, c.HouseholdID)
	if err != nil {
		return in, sp, err
	}
	absences, err := storage.ListAbsences(ctx, q, c.HouseholdID, sp.Dates[0], sp.Dates[6])
	if err != nil {
		return in, sp, err
	}
	for d := range planner.Days {
		in.Eaters[d] = len(members)
		for _, a := range absences {
			if a.Day == sp.Dates[d] {
				in.Eaters[d]--
				sp.Absent[d] = append(sp.Absent[d], a.UserID)
			}
		}
		in.Eaters[d] = max(in.Eaters[d], 0)
		if r, ok := h.Profile.Days[planner.WeekdayName(d)]; ok {
			in.Days[d] = planner.DayRules{MaxActiveMinutes: r.MaxActiveMinutes, UnavailableDevices: r.UnavailableDevices}
		}
	}
	sp.Eaters = in.Eaters
	in.Devices = h.Profile.Devices
	in.LeftoverCapDays = h.Profile.LeftoverCap()
	in.RiceCapDays = 1
	in.Fixed = fixed
	for i, slot := range settings.Slots {
		in.Slots = append(in.Slots, planner.Slot{Index: i, Day: planner.WeekdayIndex(slot.Weekday), Class: string(slot.Class), MealsCovered: slot.MealsCovered})
	}
	proposals, err := storage.ListProposals(ctx, q, c.ID)
	if err != nil {
		return in, sp, err
	}
	byID := map[string]storage.Proposal{}
	for _, p := range proposals {
		byID[p.ID] = p
	}
	for _, class := range Classes {
		for _, id := range winners[class] {
			p, ok := byID[id]
			if !ok {
				return in, sp, fmt.Errorf("winner %s is not a proposal of the cycle", id)
			}
			v, err := storage.GetRecipeVersion(ctx, q, p.RecipeID, p.RecipeVersion)
			if err != nil {
				return in, sp, err
			}
			var content recipe.Content
			if err := json.Unmarshal(v.Content, &content); err != nil {
				return in, sp, err
			}
			rice := slices.ContainsFunc(content.Ingredients, func(l recipe.Line) bool { return slices.Contains(riceIngredients, l.IngredientID) })
			in.Dishes = append(in.Dishes, planner.Dish{ID: p.ID, RecipeID: p.RecipeID, Version: p.RecipeVersion, Title: p.Title, Class: class,
				Devices: content.Devices, ActiveMinutes: content.ActiveMinutes, ShelfLifeDays: content.ShelfLifeDays, ContainsRice: rice})
		}
	}
	return in, sp, nil
}

// placePlan computes and stores the next plan version. An unsolvable plan
// returns *planner.UnsolvableError and stores nothing.
func (s *Service) placePlan(ctx context.Context, tx *sql.Tx, c storage.Cycle, settings CycleSettings, winners map[string][]string, fixed map[int]string, reason, by string, now time.Time) (StoredPlan, error) {
	in, sp, err := s.planInput(ctx, tx, c, settings, winners, fixed)
	if err != nil {
		return sp, err
	}
	plan, err := planner.Place(in)
	if err != nil {
		return sp, err
	}
	sp.Cookings, sp.Meals, sp.Warnings, sp.Penalty = plan.Cookings, plan.Meals, plan.Warnings, plan.Penalty
	sp.Hints = map[string][]string{}
	for _, ck := range plan.Cookings {
		if h := planner.SafetyHints(ck); len(h) > 0 {
			sp.Hints[ck.Dish.ID] = h
		}
	}
	version := 1
	if cur, err := storage.GetMealPlan(ctx, tx, c.HouseholdID, c.Week, 0); err == nil {
		version = cur.Version + 1
	} else if !errors.Is(err, storage.ErrNotFound) {
		return sp, err
	}
	raw, err := json.Marshal(sp)
	if err != nil {
		return sp, err
	}
	if err := storage.InsertMealPlan(ctx, tx, storage.MealPlan{ID: storage.NewID(), HouseholdID: c.HouseholdID, CycleID: c.ID, Week: c.Week,
		Version: version, Plan: raw, Reason: reason, CreatedBy: by, CreatedAt: now}); err != nil {
		return sp, err
	}
	if version > 1 {
		if err := storage.InsertOutbox(ctx, tx, c.HouseholdID, "plan.changed", map[string]any{"week": c.Week, "version": version, "reason": reason}, now); err != nil {
			return sp, err
		}
	}
	if reason == PlanPublished {
		assignment := map[int]string{}
		for _, ck := range plan.Cookings {
			assignment[ck.Slot.Index] = ck.Dish.ID
		}
		if err := s.queueOrderJob(ctx, tx, c, planInputSnapshot{input: in, assignment: assignment}, version, now); err != nil {
			return sp, err
		}
	}
	// The shopping list follows every plan version.
	return sp, s.recomputeShopping(ctx, tx, c.HouseholdID, c.Week, now)
}

// MealPlan returns a plan version (0 = latest) of a week. Members and
// service accounts with calendar:read may read plans.
func (s *Service) MealPlan(ctx context.Context, a Actor, householdID, week string, version int) (PlanView, error) {
	var v PlanView
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeCalendarRead); err != nil {
		return v, err
	}
	p, err := storage.GetMealPlan(ctx, s.db.R, householdID, week, version)
	if err != nil {
		return v, err
	}
	v.Plan = p
	if err := json.Unmarshal(p.Plan, &v.Content); err != nil {
		return v, err
	}
	if v.Versions, err = storage.ListMealPlanVersions(ctx, s.db.R, householdID, week); err != nil {
		return v, err
	}
	// Evaluated on read, so new nutrition data and target changes show at once.
	v.Nutrition, err = s.planNutrition(ctx, s.db.R, householdID, v.Content)
	return v, err
}

// currentAssignment maps slot index → dish ID of a stored plan.
func currentAssignment(sp StoredPlan) map[int]string {
	out := map[int]string{}
	for _, ck := range sp.Cookings {
		out[ck.Slot.Index] = ck.Dish.ID
	}
	return out
}

// ChangePlan stores a new plan version with dishes moved to other slots of
// their class (owners and admins). Slots not named keep being optimized.
func (s *Service) ChangePlan(ctx context.Context, userID, householdID, week string, pre Precondition, assignment map[int]string) (PlanView, error) {
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, userID, household.PermUpdateProfile); err != nil {
			return err
		}
		cur, err := storage.GetMealPlan(ctx, tx, householdID, week, 0)
		if err != nil {
			return err
		}
		if err := pre.check(int64(cur.Version)); err != nil {
			return err
		}
		c, err := storage.GetCycle(ctx, tx, householdID, week)
		if err != nil {
			return err
		}
		var sp StoredPlan
		if err := json.Unmarshal(cur.Plan, &sp); err != nil {
			return err
		}
		winners, err := s.winnersOf(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		for slot := range assignment {
			if slot < 0 || slot >= len(sp.Settings.Slots) {
				return invalid(fmt.Sprintf("/assignments/%d", slot), "unknown slot")
			}
		}
		if _, err := s.placePlan(ctx, tx, c, sp.Settings, winners, assignment, PlanChange, userID, now); err != nil {
			return planError(err)
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: userID, Action: "plan.changed",
			TargetType: "cycle", TargetID: c.ID, Details: map[string]any{"week": week, "assignments": assignment}, CreatedAt: now})
	})
	if err != nil {
		return PlanView{}, err
	}
	return s.MealPlan(ctx, UserActor(userID), householdID, week, 0)
}

// planError turns planner errors into validation errors for people.
func planError(err error) error {
	var u *planner.UnsolvableError
	if errors.As(err, &u) {
		return &ValidationError{Fields: []FieldError{{Field: "/assignments", Message: u.Error()}}}
	}
	return err
}

// Absences returns the absences of the household's members between from
// and to (ISO dates, inclusive).
func (s *Service) Absences(ctx context.Context, userID, householdID, from, to string) ([]storage.Absence, error) {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermRead); err != nil {
		return nil, err
	}
	if from == "" || to == "" {
		_, loc, err := s.loadHousehold(ctx, s.db.R, householdID)
		if err != nil {
			return nil, err
		}
		today := s.now().In(loc)
		if from == "" {
			from = today.Format(time.DateOnly)
		}
		if to == "" {
			to = today.AddDate(0, 0, 42).Format(time.DateOnly)
		}
	}
	for _, d := range []string{from, to} {
		if _, err := time.Parse(time.DateOnly, d); err != nil {
			return nil, invalid("from", "dates must be YYYY-MM-DD")
		}
	}
	return storage.ListAbsences(ctx, s.db.R, householdID, from, to)
}

// SetAbsence records that the caller does (not) eat at home on day. A
// published plan of that week gets a new version with adjusted portions;
// the dishes stay where they are.
func (s *Service) SetAbsence(ctx context.Context, userID, householdID, day string, absent bool) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, userID, household.PermRead); err != nil {
			return err
		}
		h, loc, err := s.loadHousehold(ctx, tx, householdID)
		if err != nil {
			return err
		}
		_ = h
		date, err := time.ParseInLocation(time.DateOnly, day, loc)
		if err != nil {
			return invalid("day", "must be YYYY-MM-DD")
		}
		today := time.Date(now.In(loc).Year(), now.In(loc).Month(), now.In(loc).Day(), 0, 0, 0, 0, loc)
		if date.Before(today) || date.After(today.AddDate(0, 0, maxAbsenceDaysAhead)) {
			return invalid("day", fmt.Sprintf("must be between today and %d days ahead", maxAbsenceDaysAhead))
		}
		if err := storage.SetAbsence(ctx, tx, householdID, userID, day, absent, now); err != nil {
			return err
		}
		week := cycle.WeekOf(date, loc).String()
		c, err := storage.GetCycle(ctx, tx, householdID, week)
		if errors.Is(err, storage.ErrNotFound) {
			return nil
		}
		if err != nil || c.Status != storage.CyclePublished {
			return err
		}
		cur, err := storage.GetMealPlan(ctx, tx, householdID, week, 0)
		if errors.Is(err, storage.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		var sp StoredPlan
		if err := json.Unmarshal(cur.Plan, &sp); err != nil {
			return err
		}
		winners, err := s.winnersOf(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		// Keep every dish where it is; only portions change.
		_, err = s.placePlan(ctx, tx, c, sp.Settings, winners, currentAssignment(sp), PlanAbsence, userID, now)
		return err
	})
}
