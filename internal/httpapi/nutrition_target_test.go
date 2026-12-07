// SPDX-License-Identifier: MPL-2.0

package httpapi

import "testing"

func TestNutritionTargetThroughTheAPI(t *testing.T) {
	_, hh, anna, ben := publishedWeek(t)
	base := "/api/v1/households/" + hh + "/nutrition-target"
	rr := ben.do("GET", base, nil, nil)
	tg := decodeJSON[NutritionTarget](t, rr)
	if rr.Code != 200 || tg.Enabled || tg.Protein != 20 || tg.Fat != 30 || tg.Carbs != 50 || tg.FiberPerPortion != 10 || tg.SaltMaxPerPortion != 2 ||
		tg.GroupGoals.Vegetables.MinDays != 7 || tg.GroupGoals.Meat.MaxDays != 2 ||
		tg.WeekTolerance != 5 || tg.DayTolerance != 10 || rr.Header().Get("ETag") != `"v0"` {
		t.Fatalf("defaults: %d %s", rr.Code, rr.Body)
	}
	plan := decodeJSON[MealPlan](t, anna.do("GET", "/api/v1/households/"+hh+"/plans/2026-W51", nil, nil))
	if plan.Nutrition != nil {
		t.Fatal("plan evaluated while the target is off")
	}

	update := map[string]any{"enabled": true, "preset": "protein", "protein": 30, "fat": 30, "carbs": 40, "fiberPerPortion": 12.5,
		"saltMaxPerPortion": 1.8, "sugarMaxPerPortion": 0, "weekTolerance": 4, "dayTolerance": 8,
		"groupGoals": map[string]any{"vegetables": map[string]int{"minDays": 5, "maxDays": 0}, "legumes": map[string]int{"minDays": 2, "maxDays": 0},
			"fish": map[string]int{"minDays": 1, "maxDays": 2}, "meat": map[string]int{"minDays": 0, "maxDays": 1}}}
	if rr := ben.do("PUT", base, update, map[string]string{"If-Match": `"v0"`}); rr.Code != 403 {
		t.Fatalf("member changing the target: %d", rr.Code)
	}
	if rr := anna.do("PUT", base, update, nil); rr.Code != 428 {
		t.Fatalf("without If-Match: %d", rr.Code)
	}
	bad := map[string]any{}
	for k, v := range update {
		bad[k] = v
	}
	bad["preset"] = "balanced"
	if rr := anna.do("PUT", base, bad, map[string]string{"If-Match": `"v0"`}); rr.Code != 422 && rr.Code != 400 {
		t.Fatalf("preset not matching the split: %d %s", rr.Code, rr.Body)
	}
	rr = anna.do("PUT", base, update, map[string]string{"If-Match": `"v0"`})
	if tg = decodeJSON[NutritionTarget](t, rr); rr.Code != 200 || !tg.Enabled || tg.Version != 1 || tg.FiberPerPortion != 12.5 || tg.Preset != "protein" ||
		tg.SaltMaxPerPortion != 1.8 || tg.GroupGoals.Fish.MaxDays != 2 || tg.GroupGoals.Legumes.MinDays != 2 {
		t.Fatalf("save: %d %s", rr.Code, rr.Body)
	}

	plan = decodeJSON[MealPlan](t, anna.do("GET", "/api/v1/households/"+hh+"/plans/2026-W51", nil, nil))
	n := plan.Nutrition
	if n == nil || len(n.Days) != 7 || n.Meals != 7 || n.Target.Protein != 30 || n.Target.Version != 1 || len(n.Groups) != 4 {
		t.Fatalf("plan nutrition: %+v", n)
	}

	// Clients that do not know the nutrition weight keep it unchanged.
	rec := "/api/v1/households/" + hh + "/recommendations"
	st := decodeJSON[RecommendationSettings](t, anna.do("GET", rec, nil, nil))
	if st.Weights.Nutrition == nil || *st.Weights.Nutrition != 0.15 {
		t.Fatalf("nutrition weight: %+v", st.Weights)
	}
	old := map[string]any{"weights": map[string]float64{"satisfaction": 0.4, "fairness": 0.3, "repeat": 0.1, "recency": 0.2, "diversity": 0.5},
		"mix": map[string]int{"proven": 40, "variation": 40, "new": 20}, "threshold": 8, "mixEnabled": true, "minSatisfaction": 0.3}
	st = decodeJSON[RecommendationSettings](t, anna.do("PUT", rec, old, map[string]string{"If-Match": `"v0"`}))
	if st.Version != 1 || st.Weights.Nutrition == nil || *st.Weights.Nutrition != 0.15 {
		t.Fatalf("omitted weight: %+v", st)
	}
	old["weights"].(map[string]float64)["nutrition"] = 0.3
	st = decodeJSON[RecommendationSettings](t, anna.do("PUT", rec, old, map[string]string{"If-Match": `"v1"`}))
	if st.Weights.Nutrition == nil || *st.Weights.Nutrition != 0.3 {
		t.Fatalf("changed weight: %+v", st.Weights)
	}
}
