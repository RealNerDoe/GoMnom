// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"math"
	"slices"
	"strconv"

	"github.com/RealNerDoe/GoMnom/internal/macros"
	"github.com/RealNerDoe/GoMnom/internal/planner"
	"github.com/RealNerDoe/GoMnom/internal/service"
)

func toAPIMealPlan(v service.PlanView) (MealPlan, error) {
	sp := v.Content
	dates := sp.Dates
	cookings := make([]map[string]any, 0, len(sp.Cookings))
	byDish := map[string]planner.Cooking{}
	for _, c := range sp.Cookings {
		byDish[c.Dish.ID] = c
		covers := make([]string, 0, len(c.Covers))
		for _, d := range c.Covers {
			covers = append(covers, dates[d])
		}
		devices := c.Dish.Devices
		if devices == nil {
			devices = []string{}
		}
		hints := sp.Hints[c.Dish.ID]
		if hints == nil {
			hints = []string{}
		}
		cookings = append(cookings, map[string]any{
			"slotIndex": c.Slot.Index, "date": dates[c.Slot.Day], "class": c.Slot.Class, "dishId": c.Dish.ID, "recipeId": c.Dish.RecipeID,
			"recipeVersion": c.Dish.Version, "title": c.Dish.Title, "servings": c.Servings, "covers": covers,
			"activeMinutes": c.Dish.ActiveMinutes, "devices": devices, "hints": hints, "cooked": v.Cooked[c.Slot.Index],
		})
	}
	days := make([]map[string]any, 0, planner.Days)
	for d := range planner.Days {
		meals := []map[string]any{}
		for _, m := range sp.Meals {
			if m.Day != d {
				continue
			}
			c := byDish[m.DishID]
			meals = append(meals, map[string]any{"dishId": m.DishID, "recipeId": c.Dish.RecipeID, "recipeVersion": c.Dish.Version,
				"title": m.Title, "leftover": m.Leftover, "cookedOn": dates[m.CookedOn], "portions": m.Portions})
		}
		absent := sp.Absent[d]
		if absent == nil {
			absent = []string{}
		}
		day := map[string]any{"date": dates[d], "weekday": planner.WeekdayName(d), "eaters": sp.Eaters[d], "absent": absent, "meals": meals}
		// A day of a cooking called off: its cooking day, and for a skip its
		// leftover days too (a moved cooking still feeds those).
		for slot, cc := range sp.Canceled {
			if !slices.Contains(cc.Covers, d) || cc.Mode == service.CancelNextDay && d != cc.Day {
				continue
			}
			c := map[string]any{"slotIndex": slot, "dishId": cc.DishID, "title": cc.Title, "mode": cc.Mode, "cookingDay": d == cc.Day}
			if cc.Mode == service.CancelNextDay && cc.Day+1 < planner.Days {
				c["nextDate"] = dates[cc.Day+1]
			}
			day["canceled"] = c
		}
		days = append(days, day)
	}
	warnings := make([]map[string]any, 0, len(sp.Warnings))
	for _, w := range sp.Warnings {
		warnings = append(warnings, map[string]any{"code": w.Code, "date": dates[w.Day], "dishId": w.DishID})
	}
	versions := make([]map[string]any, 0, len(v.Versions))
	for _, pv := range v.Versions {
		m := map[string]any{"version": pv.Version, "reason": pv.Reason, "createdAt": pv.CreatedAt}
		if pv.CreatedBy != "" {
			m["createdBy"] = pv.CreatedBy
		}
		versions = append(versions, m)
	}
	out := map[string]any{
		"week": v.Plan.Week, "version": v.Plan.Version, "reason": v.Plan.Reason, "createdAt": v.Plan.CreatedAt,
		"versions": versions, "days": days, "cookings": cookings, "warnings": warnings,
	}
	if n := v.Nutrition; n != nil {
		nd := make([]map[string]any, 0, len(n.Result.Days))
		for _, d := range n.Result.Days {
			day := map[string]any{"date": dates[d.Day]}
			if d.Check != nil {
				day["check"] = toMacroCheck(*d.Check)
			}
			nd = append(nd, day)
		}
		groups := make([]map[string]any, 0, len(n.Result.Groups))
		for _, g := range n.Result.Groups {
			groups = append(groups, map[string]any{"group": g.Group, "days": g.Days, "minDays": g.MinDays, "maxDays": g.MaxDays, "within": g.Within})
		}
		nut := map[string]any{"target": toNutritionTarget(n.Target, n.TargetVersion), "days": nd, "groups": groups,
			"knownMeals": n.Result.KnownMeals, "meals": n.Result.Meals}
		if n.Result.Week != nil {
			nut["week"] = toMacroCheck(*n.Result.Week)
		}
		out["nutrition"] = nut
	}
	return convertJSON[MealPlan](out)
}

// toMacroCheck rounds the shares to 0.1 % and grams to 0.1 g; they are estimates.
func toMacroCheck(c macros.Check) map[string]any {
	r := func(v float64) float64 { return math.Round(v*10) / 10 }
	m := map[string]any{"protein": r(c.Protein), "fat": r(c.Fat), "carbs": r(c.Carbs), "within": c.Within, "issues": c.Issues}
	for key, v := range map[string]*float64{"fiberPerPortion": c.Fiber, "saltPerPortion": c.Salt, "sugarPerPortion": c.Sugar} {
		if v != nil {
			m[key] = r(*v)
		}
	}
	return m
}

func (s *apiServer) GetMealPlan(ctx context.Context, req GetMealPlanRequestObject) (GetMealPlanResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	version := 0
	if req.Params.Version != nil {
		version = *req.Params.Version
	}
	v, err := s.deps.Service.MealPlan(ctx, a, req.HouseholdId, req.Week, version)
	if err != nil {
		return nil, err
	}
	out, err := toAPIMealPlan(v)
	if err != nil {
		return nil, err
	}
	etag := ETag(int64(v.Plan.Version))
	return GetMealPlan200JSONResponse{Body: out, Headers: GetMealPlan200ResponseHeaders{ETag: &etag}}, nil
}

func (s *apiServer) ChangeMealPlan(ctx context.Context, req ChangeMealPlanRequestObject) (ChangeMealPlanResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	assignment := map[int]string{}
	for k, v := range req.Body.Assignments {
		i, err := strconv.Atoi(k)
		if err != nil {
			return nil, &service.ValidationError{Fields: []service.FieldError{{Field: "/assignments/" + k, Message: "slot index must be a number"}}}
		}
		assignment[i] = v
	}
	v, err := s.deps.Service.ChangePlan(ctx, p.User.ID, req.HouseholdId, req.Week, precondition(ctx), assignment)
	if err != nil {
		return nil, err
	}
	out, err := toAPIMealPlan(v)
	if err != nil {
		return nil, err
	}
	etag := ETag(int64(v.Plan.Version))
	return ChangeMealPlan200JSONResponse{Body: out, Headers: ChangeMealPlan200ResponseHeaders{ETag: &etag}}, nil
}

func (s *apiServer) ListAbsences(ctx context.Context, req ListAbsencesRequestObject) (ListAbsencesResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	from, to := "", ""
	if req.Params.From != nil {
		from = *req.Params.From
	}
	if req.Params.To != nil {
		to = *req.Params.To
	}
	list, err := s.deps.Service.Absences(ctx, p.User.ID, req.HouseholdId, from, to)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(list))
	for _, a := range list {
		items = append(items, map[string]any{"userId": a.UserID, "displayName": a.DisplayName, "day": a.Day})
	}
	out, err := convertJSON[AbsenceList](map[string]any{"items": items})
	if err != nil {
		return nil, err
	}
	return ListAbsences200JSONResponse(out), nil
}

func (s *apiServer) AddAbsence(ctx context.Context, req AddAbsenceRequestObject) (AddAbsenceResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.SetAbsence(ctx, p.User.ID, req.HouseholdId, req.Day, true); err != nil {
		return nil, err
	}
	return AddAbsence204Response{}, nil
}

func (s *apiServer) RemoveAbsence(ctx context.Context, req RemoveAbsenceRequestObject) (RemoveAbsenceResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.SetAbsence(ctx, p.User.ID, req.HouseholdId, req.Day, false); err != nil {
		return nil, err
	}
	return RemoveAbsence204Response{}, nil
}

// slotIndex parses a slot; a malformed one becomes -1, which the service
// rejects only after the access check (no hint about foreign households).
func slotIndex(raw string) int {
	if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
		return n
	}
	return -1
}

func (s *apiServer) CancelCooking(ctx context.Context, req CancelCookingRequestObject) (CancelCookingResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	slot := slotIndex(req.Slot)
	v, err := s.deps.Service.CancelCooking(ctx, p.User.ID, req.HouseholdId, req.Week, slot, string(req.Body.Mode), precondition(ctx))
	if err != nil {
		return nil, err
	}
	out, err := toAPIMealPlan(v)
	if err != nil {
		return nil, err
	}
	etag := ETag(int64(v.Plan.Version))
	return CancelCooking200JSONResponse{Body: out, Headers: CancelCooking200ResponseHeaders{ETag: &etag}}, nil
}

func (s *apiServer) RestoreCooking(ctx context.Context, req RestoreCookingRequestObject) (RestoreCookingResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	slot := slotIndex(req.Slot)
	v, err := s.deps.Service.RestoreCooking(ctx, p.User.ID, req.HouseholdId, req.Week, slot, precondition(ctx))
	if err != nil {
		return nil, err
	}
	out, err := toAPIMealPlan(v)
	if err != nil {
		return nil, err
	}
	etag := ETag(int64(v.Plan.Version))
	return RestoreCooking200JSONResponse{Body: out, Headers: RestoreCooking200ResponseHeaders{ETag: &etag}}, nil
}
