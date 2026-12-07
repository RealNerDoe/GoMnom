// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"math"

	"github.com/RealNerDoe/GoMnom/internal/macros"
)

func toFoodGroupGoal(g macros.GroupGoal) FoodGroupGoal {
	return FoodGroupGoal{MinDays: g.MinDays, MaxDays: g.MaxDays}
}

func fromFoodGroupGoal(g FoodGroupGoal) macros.GroupGoal {
	return macros.GroupGoal{MinDays: g.MinDays, MaxDays: g.MaxDays}
}

func toNutritionTarget(t macros.Target, version int64) NutritionTarget {
	out := NutritionTarget{Enabled: t.Enabled, Preset: NutritionTargetPreset(t.Preset), Protein: t.Protein, Fat: t.Fat, Carbs: t.Carbs,
		WeekTolerance: t.WeekTolerance, DayTolerance: t.DayTolerance, FiberPerPortion: float32(t.FiberPerPortion),
		SaltMaxPerPortion: float32(t.SaltMaxPerPortion), SugarMaxPerPortion: float32(t.SugarMaxPerPortion), Version: version}
	g := t.GroupGoals
	out.GroupGoals.Vegetables, out.GroupGoals.Legumes = toFoodGroupGoal(g[macros.GroupVegetables]), toFoodGroupGoal(g[macros.GroupLegumes])
	out.GroupGoals.Fish, out.GroupGoals.Meat = toFoodGroupGoal(g[macros.GroupFish]), toFoodGroupGoal(g[macros.GroupMeat])
	return out
}

// grams keeps float32 values from the wire at 0.1 g.
func grams(v float32) float64 { return math.Round(float64(v)*10) / 10 }

func (s *apiServer) GetNutritionTarget(ctx context.Context, req GetNutritionTargetRequestObject) (GetNutritionTargetResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	t, version, err := s.deps.Service.NutritionTarget(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	etag := ETag(version)
	return GetNutritionTarget200JSONResponse{Body: toNutritionTarget(t, version), Headers: GetNutritionTarget200ResponseHeaders{ETag: &etag}}, nil
}

func (s *apiServer) SetNutritionTarget(ctx context.Context, req SetNutritionTargetRequestObject) (SetNutritionTargetResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	in := macros.Target{Enabled: b.Enabled, Preset: string(b.Preset), Protein: b.Protein, Fat: b.Fat, Carbs: b.Carbs,
		WeekTolerance: b.WeekTolerance, DayTolerance: b.DayTolerance, FiberPerPortion: grams(b.FiberPerPortion),
		SaltMaxPerPortion: grams(b.SaltMaxPerPortion), SugarMaxPerPortion: grams(b.SugarMaxPerPortion),
		GroupGoals: map[string]macros.GroupGoal{
			macros.GroupVegetables: fromFoodGroupGoal(b.GroupGoals.Vegetables), macros.GroupLegumes: fromFoodGroupGoal(b.GroupGoals.Legumes),
			macros.GroupFish: fromFoodGroupGoal(b.GroupGoals.Fish), macros.GroupMeat: fromFoodGroupGoal(b.GroupGoals.Meat),
		}}
	t, version, err := s.deps.Service.SetNutritionTarget(ctx, p.User.ID, req.HouseholdId, precondition(ctx), in)
	if err != nil {
		return nil, err
	}
	etag := ETag(version)
	return SetNutritionTarget200JSONResponse{Body: toNutritionTarget(t, version), Headers: SetNutritionTarget200ResponseHeaders{ETag: &etag}}, nil
}
