// SPDX-License-Identifier: MPL-2.0

package service

import (
	"encoding/json"
	"errors"
	"math/big"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/planner"
	"github.com/RealNerDoe/GoMnom/internal/selection"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func (e *cycleEnv) publish() {
	e.t.Helper()
	e.tick(at(2026, 12, 6, 9, 0))
	e.voteAll(week, selection.Like)
	e.tick(at(2026, 12, 8, 18, 0))
	// Two members vote equally: lottery, no runoff.
	if c := e.cycle(week); c.Status != storage.CyclePublished {
		e.t.Fatalf("status %s (%s)", c.Status, c.Attention)
	}
}

func (e *cycleEnv) plan(version int) PlanView {
	e.t.Helper()
	v, err := e.svc.MealPlan(e.ctx, UserActor(e.members[0]), e.hh, week, version)
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

func TestPlanAtPublish(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	v := e.plan(0)
	if v.Plan.Version != 1 || v.Plan.Reason != PlanPublished || len(v.Content.Meals) != 7 || len(v.Content.Cookings) != 5 {
		t.Fatalf("plan: %+v", v.Plan)
	}
	if v.Content.Dates[0] != "2026-12-14" || v.Content.Dates[6] != "2026-12-20" {
		t.Fatalf("dates: %v", v.Content.Dates)
	}
	for _, ck := range v.Content.Cookings {
		want := 2 * ck.Slot.MealsCovered
		if ck.Servings != want {
			t.Fatalf("%s: %d servings, want %d", ck.Dish.Title, ck.Servings, want)
		}
		if ck.Slot.MealsCovered > 1 && len(v.Content.Hints[ck.Dish.ID]) == 0 {
			t.Fatalf("leftovers of %s without food safety hints", ck.Dish.Title)
		}
	}
	// The stored version cannot be changed.
	if _, err := e.db.W.ExecContext(e.ctx, `UPDATE meal_plans SET reason = 'change'`); err == nil {
		t.Fatal("plan version was changed")
	}
}

func TestAbsenceAdjustsPortions(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	before := e.plan(0)
	e.clock.Set(at(2026, 12, 10, 12, 0))
	if err := e.svc.SetAbsence(e.ctx, e.members[1], e.hh, "2026-12-15", true); err != nil { // Tuesday
		t.Fatal(err)
	}
	after := e.plan(0)
	if after.Plan.Version != 2 || after.Plan.Reason != PlanAbsence || after.Content.Eaters[1] != 1 || len(after.Content.Absent[1]) != 1 {
		t.Fatalf("after absence: v%d %s eaters %v", after.Plan.Version, after.Plan.Reason, after.Content.Eaters)
	}
	// Dishes stay where they were; only the Monday batch shrinks to 3.
	if currentAssignmentString(before.Content) != currentAssignmentString(after.Content) {
		t.Fatal("absence moved dishes")
	}
	if after.Content.Cookings[0].Servings != 3 {
		t.Fatalf("Monday batch servings %d", after.Content.Cookings[0].Servings)
	}
	var verr *ValidationError
	if err := e.svc.SetAbsence(e.ctx, e.members[1], e.hh, "2026-12-01", true); !errors.As(err, &verr) {
		t.Fatalf("absence in the past: %v", err)
	}
	if list, err := e.svc.Absences(e.ctx, e.members[0], e.hh, "2026-12-14", "2026-12-20"); err != nil || len(list) != 1 {
		t.Fatalf("absences: %v %v", list, err)
	}
	if n := e.outbox("plan.changed"); n != 1 {
		t.Fatalf("plan.changed events: %d", n)
	}
}

func currentAssignmentString(sp StoredPlan) string {
	b, _ := json.Marshal(currentAssignment(sp))
	return string(b)
}

func TestChangePlan(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	v := e.plan(0)
	var batch []string
	for _, ck := range v.Content.Cookings {
		if ck.Slot.Class == "batch" {
			batch = append(batch, ck.Dish.ID)
		}
	}
	// Swap the two batch dishes: Monday's goes to Thursday.
	swap := map[int]string{0: batch[1], 2: batch[0]}
	if _, err := e.svc.ChangePlan(e.ctx, e.members[1], e.hh, week, Precondition{Version: 1}, swap); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member changes the plan: %v", err)
	}
	if _, err := e.svc.ChangePlan(e.ctx, e.members[0], e.hh, week, Precondition{Version: 7}, swap); !errors.Is(err, ErrVersionMismatch) {
		t.Fatalf("stale version: %v", err)
	}
	got, err := e.svc.ChangePlan(e.ctx, e.members[0], e.hh, week, Precondition{Version: 1}, swap)
	if err != nil {
		t.Fatal(err)
	}
	if got.Plan.Version != 2 || got.Plan.Reason != PlanChange || currentAssignment(got.Content)[0] != batch[1] || len(got.Versions) != 2 {
		t.Fatalf("changed plan: %+v", got.Plan)
	}
	// The first version stays readable.
	if old := e.plan(1); currentAssignment(old.Content)[0] != batch[0] {
		t.Fatal("version 1 changed")
	}
	// A single dish cannot go to a batch slot.
	var verr *ValidationError
	if _, err := e.svc.ChangePlan(e.ctx, e.members[0], e.hh, week, Precondition{Any: true}, map[int]string{0: currentAssignment(got.Content)[1]}); !errors.As(err, &verr) {
		t.Fatalf("wrong class: %v", err)
	}
}

func TestUnsolvablePlanNeedsAttention(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.tick(at(2026, 12, 6, 9, 0))
	e.voteAll(week, selection.Like)
	// After the vote opened, the stove becomes unavailable on both batch days.
	h, _ := storage.GetHousehold(e.ctx, e.db.R, e.hh)
	var p household.Profile
	_ = json.Unmarshal(h.Profile, &p)
	p.Days = map[string]household.DayRules{"monday": {UnavailableDevices: []string{"stove"}}, "thursday": {UnavailableDevices: []string{"stove"}}}
	h.Profile, _ = json.Marshal(p)
	if _, err := storage.UpdateHousehold(e.ctx, e.db.W, h, h.Version, e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	e.tick(at(2026, 12, 8, 18, 0))
	c := e.cycle(week)
	if c.Status != storage.CycleNeedsAttention || c.Attention != AttentionPlanUnsolvable {
		t.Fatalf("status %s %s", c.Status, c.Attention)
	}
	if _, err := e.svc.MealPlan(e.ctx, UserActor(e.members[0]), e.hh, week, 0); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("no plan may exist: %v", err)
	}
	// Overriding with the same winners does not help: it is explained.
	v := e.view(e.members[0], week)
	winners := map[string][]string{}
	for class, d := range v.Decisions {
		winners[class] = d.Winners
	}
	var verr *ValidationError
	if _, err := e.svc.OverrideWinners(e.ctx, e.members[0], e.hh, week, winners, "trotzdem"); !errors.As(err, &verr) {
		t.Fatalf("override into an unsolvable plan: %v", err)
	}
}

// shoppingFrom reports whether any computed shopping item comes from dish.
func shoppingFrom(v ShoppingView, dishID string) bool {
	for _, it := range v.Items {
		if it.Obsolete {
			continue
		}
		for _, src := range DecodeComputed(it.Computed).Sources {
			if src.DishID == dishID {
				return true
			}
		}
	}
	return false
}

func TestCancelCooking(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	v := e.plan(0)
	// Default template: Monday batch (slot 0), Wednesday single (slot 1),
	// Thursday batch (slot 2), Saturday and Sunday single.
	wed := currentAssignment(v.Content)[1]
	mon := currentAssignment(v.Content)[0]
	if _, err := e.svc.CancelCooking(e.ctx, e.members[1], e.hh, week, 1, CancelSkip, Precondition{Any: true}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member cancels: %v", err)
	}
	var verr *ValidationError
	if _, err := e.svc.CancelCooking(e.ctx, e.members[0], e.hh, week, 1, CancelNextDay, Precondition{Any: true}); !errors.As(err, &verr) {
		t.Fatalf("a single cooking moved to the next day: %v", err)
	}

	// Skip Wednesday: no meal that day, the dish leaves the shopping list.
	got, err := e.svc.CancelCooking(e.ctx, e.members[0], e.hh, week, 1, CancelSkip, Precondition{Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got.Plan.Reason != PlanChange || len(got.Content.Cookings) != 4 || got.Content.Canceled[1].DishID != wed {
		t.Fatalf("after skip: %s, %d cookings, %+v", got.Plan.Reason, len(got.Content.Cookings), got.Content.Canceled)
	}
	for _, m := range got.Content.Meals {
		if m.Day == 2 {
			t.Fatalf("Wednesday still has %s", m.Title)
		}
	}
	if shoppingFrom(e.shopping(), wed) {
		t.Fatal("the skipped dish is still on the shopping list")
	}
	if n := e.outbox("plan.cooking_canceled"); n != 1 {
		t.Fatalf("cancel events: %d", n)
	}

	// The Monday batch is cooked on Tuesday for Tuesday only.
	got, err = e.svc.CancelCooking(e.ctx, e.members[0], e.hh, week, 0, CancelNextDay, Precondition{Any: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, ck := range got.Content.Cookings {
		if ck.Dish.ID == mon && (ck.Slot.Day != 1 || ck.Servings != 2 || len(ck.Covers) != 1) {
			t.Fatalf("moved batch: day %d, %d servings, covers %v", ck.Slot.Day, ck.Servings, ck.Covers)
		}
	}

	// A later version (an absence) keeps both.
	e.clock.Set(at(2026, 12, 10, 12, 0))
	if err := e.svc.SetAbsence(e.ctx, e.members[1], e.hh, "2026-12-19", true); err != nil {
		t.Fatal(err)
	}
	if after := e.plan(0); len(after.Content.Canceled) != 2 || len(after.Content.Cookings) != 4 {
		t.Fatalf("absence lost the cancellations: %+v", after.Content.Canceled)
	}

	// Undo Wednesday: the dish is back, on the list too.
	got, err = e.svc.RestoreCooking(e.ctx, e.members[0], e.hh, week, 1, Precondition{Any: true})
	if err != nil {
		t.Fatal(err)
	}
	if currentAssignment(got.Content)[1] != wed || len(got.Content.Canceled) != 1 || !shoppingFrom(e.shopping(), wed) {
		t.Fatalf("after restore: %v %+v", currentAssignment(got.Content), got.Content.Canceled)
	}

	// Days that are over can still be called off and back on, but a
	// batch does not move to a day that is over.
	e.clock.Set(at(2026, 12, 16, 9, 0)) // Wednesday
	if _, err := e.svc.RestoreCooking(e.ctx, e.members[0], e.hh, week, 0, Precondition{Any: true}); err != nil {
		t.Fatalf("restore a past day: %v", err)
	}
	if _, err := e.svc.CancelCooking(e.ctx, e.members[0], e.hh, week, 0, CancelNextDay, Precondition{Any: true}); !errors.As(err, &verr) || verr.Fields[0].Field != "mode" {
		t.Fatalf("moved to a day that is over: %v", err)
	}
	got, err = e.svc.CancelCooking(e.ctx, e.members[0], e.hh, week, 0, CancelSkip, Precondition{Any: true})
	if err != nil {
		t.Fatalf("call off a past day: %v", err)
	}
	if got.Content.Canceled[0].DishID != mon || shoppingFrom(e.shopping(), mon) {
		t.Fatalf("past day called off: %+v", got.Content.Canceled)
	}
	if _, err := e.svc.CancelCooking(e.ctx, e.members[0], e.hh, week, 1, CancelSkip, Precondition{Any: true}); err != nil {
		t.Fatalf("cancel today: %v", err)
	}
}

// Yesterday's batch is cooked today instead; once cooked, the call-off
// cannot be undone any more.
func TestCancelYesterdayToToday(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	owner := e.members[0]
	e.clock.Set(at(2026, 12, 15, 9, 0)) // Tuesday; the Monday batch was not cooked
	if _, err := e.svc.CancelCooking(e.ctx, owner, e.hh, week, 0, CancelNextDay, Precondition{Any: true}); err != nil {
		t.Fatalf("move yesterday's batch to today: %v", err)
	}
	if err := e.svc.MarkCooked(e.ctx, owner, e.hh, week, 0); err != nil {
		t.Fatal(err)
	}
	var verr *ValidationError
	if _, err := e.svc.RestoreCooking(e.ctx, owner, e.hh, week, 0, Precondition{Any: true}); !errors.As(err, &verr) {
		t.Fatalf("restore a cooked dish: %v", err)
	}
}

// A skipped dish counts as not eaten for the next vote.
func TestSkippedWinIsNotRecent(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	v := e.plan(0)
	ck := v.Content.Cookings[1]
	if _, err := e.svc.CancelCooking(e.ctx, e.members[0], e.hh, week, ck.Slot.Index, CancelSkip, Precondition{Any: true}); err != nil {
		t.Fatal(err)
	}
	skipped, err := skippedWins(e.ctx, e.db.R, e.hh, week, week)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped[ck.Dish.RecipeID]) != 1 || skipped[ck.Dish.RecipeID][0] != week {
		t.Fatalf("skipped: %v", skipped)
	}
}

func TestCancelCookingEdgeCases(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	owner := e.members[0]
	var verr *ValidationError

	// Unknown slots and modes are rejected; a stale version too.
	if _, err := e.svc.CancelCooking(e.ctx, owner, e.hh, week, 9, CancelSkip, Precondition{Any: true}); !errors.As(err, &verr) {
		t.Fatalf("unknown slot: %v", err)
	}
	if _, err := e.svc.CancelCooking(e.ctx, owner, e.hh, week, -1, CancelSkip, Precondition{Any: true}); !errors.As(err, &verr) {
		t.Fatalf("negative slot: %v", err)
	}
	if _, err := e.svc.CancelCooking(e.ctx, owner, e.hh, week, 1, "later", Precondition{Any: true}); !errors.As(err, &verr) {
		t.Fatalf("unknown mode: %v", err)
	}
	if _, err := e.svc.CancelCooking(e.ctx, owner, e.hh, week, 1, CancelSkip, Precondition{Version: 9}); !errors.Is(err, ErrVersionMismatch) {
		t.Fatalf("stale version: %v", err)
	}
	if _, err := e.svc.RestoreCooking(e.ctx, owner, e.hh, week, 1, Precondition{Any: true}); !errors.As(err, &verr) {
		t.Fatalf("restore what is not called off: %v", err)
	}
	// Strangers do not even learn that the household exists.
	if _, err := e.svc.CancelCooking(e.ctx, "stranger", e.hh, week, 1, CancelSkip, Precondition{Any: true}); err == nil || errors.As(err, &verr) {
		t.Fatalf("stranger: %v", err)
	}

	// A dish marked as cooked cannot be called off.
	e.clock.Set(at(2026, 12, 14, 19, 0)) // Monday evening
	if err := e.svc.MarkCooked(e.ctx, owner, e.hh, week, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CancelCooking(e.ctx, owner, e.hh, week, 0, CancelSkip, Precondition{Any: true}); !errors.As(err, &verr) {
		t.Fatalf("cooked dish called off: %v", err)
	}

	// Thursday's batch moves to Friday, and is then called off entirely;
	// undo brings it back to Thursday.
	thu := currentAssignment(e.plan(0).Content)[2]
	if _, err := e.svc.CancelCooking(e.ctx, owner, e.hh, week, 2, CancelNextDay, Precondition{Any: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CancelCooking(e.ctx, owner, e.hh, week, 2, CancelNextDay, Precondition{Any: true}); !errors.As(err, &verr) {
		t.Fatalf("moved twice: %v", err)
	}
	got, err := e.svc.CancelCooking(e.ctx, owner, e.hh, week, 2, CancelSkip, Precondition{Any: true})
	if err != nil {
		t.Fatalf("moved, then called off: %v", err)
	}
	if cc := got.Content.Canceled[2]; cc.Mode != CancelSkip || cc.Day != 3 || len(cc.Covers) != 2 {
		t.Fatalf("called off after moving: %+v", cc)
	}
	for _, m := range got.Content.Meals {
		if m.DishID == thu {
			t.Fatalf("dish still eaten on day %d", m.Day)
		}
	}
	got, err = e.svc.RestoreCooking(e.ctx, owner, e.hh, week, 2, Precondition{Any: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, ck := range got.Content.Cookings {
		if ck.Dish.ID == thu && (ck.Slot.Day != 3 || ck.Servings != 4) {
			t.Fatalf("restored to day %d, %d servings", ck.Slot.Day, ck.Servings)
		}
	}
}

// Moving a batch fails, with a reason, when the next day lacks its appliance.
func TestCancelNextDayNeedsTheAppliance(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	var ck planner.Cooking
	for _, c := range e.plan(0).Content.Cookings {
		if c.Slot.MealsCovered > 1 && len(c.Dish.Devices) > 0 {
			ck = c
			break
		}
	}
	if ck.Dish.ID == "" {
		t.Fatal("no batch dish with an appliance in the starter plan")
	}
	h, _ := storage.GetHousehold(e.ctx, e.db.R, e.hh)
	var p household.Profile
	_ = json.Unmarshal(h.Profile, &p)
	p.Days = map[string]household.DayRules{planner.WeekdayName(ck.Slot.Day + 1): {UnavailableDevices: ck.Dish.Devices}}
	h.Profile, _ = json.Marshal(p)
	if _, err := storage.UpdateHousehold(e.ctx, e.db.W, h, h.Version, e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	var verr *ValidationError
	if _, err := e.svc.CancelCooking(e.ctx, e.members[0], e.hh, week, ck.Slot.Index, CancelNextDay, Precondition{Any: true}); !errors.As(err, &verr) {
		t.Fatalf("moved to a day without the appliance: %v", err)
	}
	if v := e.plan(0); v.Plan.Version != 1 || len(v.Content.Canceled) != 0 {
		t.Fatal("a failed move changed the plan")
	}
}

// The nutrition check of a plan copes with days without a meal.
func TestCanceledDayWithNutritionTarget(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.giveNutrition()
	tg, _, err := e.svc.NutritionTarget(e.ctx, e.members[0], e.hh)
	if err != nil {
		t.Fatal(err)
	}
	tg.Enabled = true
	if _, _, err := e.svc.SetNutritionTarget(e.ctx, e.members[0], e.hh, Precondition{Version: 0}, tg); err != nil {
		t.Fatal(err)
	}
	e.publish()
	got, err := e.svc.CancelCooking(e.ctx, e.members[0], e.hh, week, 1, CancelSkip, Precondition{Any: true})
	if err != nil {
		t.Fatal(err)
	}
	if got.Nutrition == nil || got.Nutrition.Result.Meals != 6 {
		t.Fatalf("nutrition after a call-off: %+v", got.Nutrition)
	}
}

// A checked item of a dish called off was bought anyway: it goes into the
// pantry once, and unchecking takes it out again.
func TestCancelCookingStocksBoughtItems(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	wed := currentAssignment(e.plan(0).Content)[1]
	// An item needed by the Wednesday dish alone, in a pantry unit.
	var item storage.ShoppingItem
	for _, it := range e.shopping().Items {
		src := DecodeComputed(it.Computed).Sources
		if it.IngredientID != "" && pantryUnit(it.Unit) && len(src) == 1 && src[0].DishID == wed && DecodeComputed(it.Computed).Buy != "" {
			item = it
			break
		}
	}
	if item.ID == "" {
		t.Skip("the Wednesday dish has no item of its own")
	}
	yes, no := true, false
	checked, err := e.svc.ChangeItem(e.ctx, e.members[1], e.hh, item.ID, Precondition{Any: true}, ItemChange{Checked: &yes})
	if err != nil {
		t.Fatal(err)
	}
	bought, _ := new(big.Rat).SetString(checked.CheckedBuy)
	stock := func() *big.Rat {
		t.Helper()
		p, err := e.svc.Pantry(e.ctx, e.members[0], e.hh)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range p {
			if it.IngredientID == item.IngredientID && it.Unit == item.Unit {
				return it.Amount
			}
		}
		return new(big.Rat)
	}
	find := func() storage.ShoppingItem {
		t.Helper()
		for _, it := range e.shopping().Items {
			if it.ID == item.ID {
				return it
			}
		}
		t.Fatal("the item is gone")
		return storage.ShoppingItem{}
	}
	before := stock()

	if _, err := e.svc.CancelCooking(e.ctx, e.members[0], e.hh, week, 1, CancelSkip, Precondition{Any: true}); err != nil {
		t.Fatal(err)
	}
	if it := find(); !it.Obsolete || !it.Checked || it.Stocked != bought.RatString() {
		t.Fatalf("after the call-off: obsolete %v, checked %v, stocked %q", it.Obsolete, it.Checked, it.Stocked)
	}
	want := new(big.Rat).Add(before, bought)
	if got := stock(); got.Cmp(want) != 0 {
		t.Fatalf("pantry %s, want %s", got.RatString(), want.RatString())
	}
	var reason, delta string
	if err := e.db.R.QueryRowContext(e.ctx, `SELECT reason, delta FROM pantry_log WHERE household_id = ? AND ingredient_id = ? ORDER BY created_at DESC LIMIT 1`,
		e.hh, item.IngredientID).Scan(&reason, &delta); err != nil || reason != "obsolete" || delta != bought.RatString() {
		t.Fatalf("pantry log: %q %q %v", reason, delta, err)
	}

	// Another plan version does not book it twice.
	e.clock.Set(at(2026, 12, 10, 12, 0))
	if err := e.svc.SetAbsence(e.ctx, e.members[1], e.hh, "2026-12-19", true); err != nil {
		t.Fatal(err)
	}
	if got := stock(); got.Cmp(want) != 0 {
		t.Fatalf("booked twice: pantry %s, want %s", got.RatString(), want.RatString())
	}

	// Undone: needed again, still checked, the stock stays where it is.
	if _, err := e.svc.RestoreCooking(e.ctx, e.members[0], e.hh, week, 1, Precondition{Any: true}); err != nil {
		t.Fatal(err)
	}
	if it := find(); it.Obsolete || !it.Checked || it.Stocked == "" {
		t.Fatalf("after the undo: obsolete %v, checked %v, stocked %q", it.Obsolete, it.Checked, it.Stocked)
	}
	if got := stock(); got.Cmp(want) != 0 {
		t.Fatalf("after the undo: pantry %s, want %s", got.RatString(), want.RatString())
	}

	// Unchecked after all: the booking is taken back.
	if _, err := e.svc.ChangeItem(e.ctx, e.members[1], e.hh, item.ID, Precondition{Any: true}, ItemChange{Checked: &no}); err != nil {
		t.Fatal(err)
	}
	if got := stock(); got.Cmp(before) != 0 {
		t.Fatalf("after unchecking: pantry %s, want %s", got.RatString(), before.RatString())
	}
	if it := find(); it.Stocked != "" || it.Checked {
		t.Fatalf("after unchecking: checked %v, stocked %q", it.Checked, it.Stocked)
	}

	// Called off again: the unchecked item leaves the list.
	if _, err := e.svc.CancelCooking(e.ctx, e.members[0], e.hh, week, 1, CancelSkip, Precondition{Any: true}); err != nil {
		t.Fatal(err)
	}
	for _, it := range e.shopping().Items {
		if it.ID == item.ID {
			t.Fatal("an unchecked item of a dish called off stays on the list")
		}
	}
}
