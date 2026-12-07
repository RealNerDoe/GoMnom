// SPDX-License-Identifier: MPL-2.0

package service

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/RealNerDoe/GoMnom/internal/estimate"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/macros"
	"github.com/RealNerDoe/GoMnom/internal/planner"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func loadNutritionTarget(ctx context.Context, q storage.Querier, hh string) (macros.Target, int64, error) {
	raw, version, err := storage.GetNutritionTarget(ctx, q, hh)
	t := macros.Defaults()
	if err != nil || raw == nil {
		return t, version, err
	}
	return t, version, json.Unmarshal(raw, &t)
}

// NutritionTarget returns the household's target for the energy split.
func (s *Service) NutritionTarget(ctx context.Context, userID, hh string) (macros.Target, int64, error) {
	if _, err := s.membership(ctx, s.db.R, hh, userID, household.PermRead); err != nil {
		return macros.Target{}, 0, err
	}
	return loadNutritionTarget(ctx, s.db.R, hh)
}

// SetNutritionTarget changes the target (owners and admins). Each save is
// a new version.
func (s *Service) SetNutritionTarget(ctx context.Context, userID, hh string, pre Precondition, in macros.Target) (macros.Target, int64, error) {
	var e ValidationError
	for _, p := range in.Validate() {
		e.Fields = append(e.Fields, FieldError{p.Field, p.Message})
	}
	slices.SortFunc(e.Fields, func(a, b FieldError) int { return cmp.Compare(a.Field, b.Field) })
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, hh, userID, household.PermUpdateProfile); err != nil {
			return err
		}
		if len(e.Fields) > 0 {
			return &e
		}
		_, version, err := loadNutritionTarget(ctx, tx, hh)
		if err != nil {
			return err
		}
		if err := pre.check(version); err != nil {
			return err
		}
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		if err := storage.SaveNutritionTarget(ctx, tx, hh, raw, version, userID, now); err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return ErrVersionMismatch
			}
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: hh, ActorUserID: userID, Action: "nutrition.target_changed",
			TargetType: "household", TargetID: hh, Details: map[string]any{"target": in}, CreatedAt: now})
	})
	if err != nil {
		return macros.Target{}, 0, err
	}
	return loadNutritionTarget(ctx, s.db.R, hh)
}

// nutritionData returns the effective per-100-g data of a household.
func nutritionData(ctx context.Context, q storage.Querier, hh string) (map[string]estimate.Nutrition, error) {
	nut, err := storage.EffectiveNutrition(ctx, q, hh)
	if err != nil {
		return nil, err
	}
	data := make(map[string]estimate.Nutrition, len(nut))
	for id, n := range nut {
		data[id] = n.Nutrition
	}
	return data, nil
}

// portionAmounts estimates protein, fat, carbs and fiber of one serving;
// nil if one of the three macros is unknown.
func portionAmounts(c recipe.Content, lookup recipe.Lookup, data map[string]estimate.Nutrition) *macros.Amounts {
	ps := estimate.RecipeNutrition(c, lookup, data).PerServing
	if ps["protein"] == nil || ps["fat"] == nil || ps["carbs"] == nil {
		return nil
	}
	a := macros.Amounts{Protein: *ps["protein"], Fat: *ps["fat"], Carbs: *ps["carbs"]}
	if ps["fiber"] != nil {
		a.Fiber, a.FiberKnown = *ps["fiber"], true
	}
	if ps["salt"] != nil {
		a.Salt, a.SaltKnown = *ps["salt"], true
	}
	if ps["sugar"] != nil {
		a.Sugar, a.SugarKnown = *ps["sugar"], true
	}
	return &a
}

// dishGroups returns the food groups a serving of c counts for.
func dishGroups(c recipe.Content, lookup recipe.Lookup) map[string]bool {
	return macros.DishGroups(estimate.GramsByGroup(c, lookup, macros.GroupOf))
}

// PlanNutrition is a plan's energy split compared with the target.
type PlanNutrition struct {
	Target        macros.Target
	TargetVersion int64
	Result        macros.WeekResult
}

// planNutrition evaluates a stored plan with the current nutrition data;
// nil if the household's target is off.
func (s *Service) planNutrition(ctx context.Context, q storage.Querier, hh string, sp StoredPlan) (*PlanNutrition, error) {
	target, version, err := loadNutritionTarget(ctx, q, hh)
	if err != nil || !target.Enabled {
		return nil, err
	}
	lookup, err := lookupFor(ctx, q, hh)
	if err != nil {
		return nil, err
	}
	data, err := nutritionData(ctx, q, hh)
	if err != nil {
		return nil, err
	}
	h, _, err := s.loadHousehold(ctx, q, hh)
	if err != nil {
		return nil, err
	}
	perDish := map[string]*macros.Amounts{}
	groups := map[string]map[string]bool{}
	for _, ck := range sp.Cookings {
		v, err := storage.GetRecipeVersion(ctx, q, ck.Dish.RecipeID, ck.Dish.Version)
		if errors.Is(err, storage.ErrNotFound) {
			perDish[ck.Dish.ID] = nil
			continue
		}
		if err != nil {
			return nil, err
		}
		var content recipe.Content
		if err := json.Unmarshal(v.Content, &content); err != nil {
			return nil, err
		}
		perDish[ck.Dish.ID] = portionAmounts(content, lookup, data)
		groups[ck.Dish.ID] = dishGroups(content, lookup)
	}
	meals := make([]macros.Meal, 0, len(sp.Meals))
	for _, m := range sp.Meals {
		meals = append(meals, macros.Meal{Day: m.Day, Portions: m.Portions, PerServing: perDish[m.DishID], Groups: groups[m.DishID]})
	}
	return &PlanNutrition{Target: target, TargetVersion: version, Result: target.Evaluate(meals, planner.Days, macros.HiddenGroups(h.Profile.DietTags))}, nil
}
