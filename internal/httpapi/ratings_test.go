// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestRatingsThroughTheAPI(t *testing.T) {
	_, hh, anna, ben := publishedWeek(t)
	plan := decodeJSON[MealPlan](t, anna.do("GET", "/api/v1/households/"+hh+"/plans/2026-W51", nil, nil))
	ck := plan.Cookings[0]
	slot := strconv.Itoa(ck.SlotIndex)
	rate := "/api/v1/households/" + hh + "/ratings/2026-W51/" + slot

	if rr := anna.do("PUT", rate, map[string]any{"taste": 5}, nil); rr.Code != 409 {
		t.Fatalf("before cooking: %d %s", rr.Code, rr.Body)
	}
	if rr := anna.do("POST", "/api/v1/households/"+hh+"/plans/2026-W51/cookings/"+slot+"/cooked", nil, nil); rr.Code != 204 {
		t.Fatalf("cooked: %d %s", rr.Code, rr.Body)
	}
	mine := decodeJSON[MyRatings](t, ben.do("GET", "/api/v1/households/"+hh+"/ratings", nil, nil))
	if len(mine.Pending) != 1 || mine.Pending[0].Title != ck.Title {
		t.Fatalf("pending: %+v", mine)
	}
	if rr := ben.do("PUT", rate, map[string]any{"taste": 6}, nil); rr.Code != 400 && rr.Code != 422 {
		t.Fatalf("taste 6: %d", rr.Code)
	}
	r := decodeJSON[Rating](t, ben.do("PUT", rate, map[string]any{"taste": 2, "effort": "too_much", "repeat": "no", "comment": "zu scharf"}, nil))
	if r.Taste == nil || *r.Taste != 2 || r.Comment == nil || *r.Comment != "zu scharf" {
		t.Fatalf("rating: %+v", r)
	}
	if rr := anna.do("PUT", rate, map[string]any{"skip": true}, nil); rr.Code != 200 {
		t.Fatalf("skip: %d", rr.Code)
	}
	// Anna sees neither Ben's comment nor, with a single other rater, his
	// values: the average would be his rating (audit finding L5).
	rr := anna.do("GET", "/api/v1/households/"+hh+"/recipes/"+ck.RecipeId+"/rating-summary", nil, nil)
	sum := decodeJSON[RatingSummary](t, rr)
	if sum.Count != 1 || !sum.TooFew || sum.AvgTaste != nil || len(sum.Repeat) != 0 || containsAny(rr.Body.String(), "zu scharf", "ben") {
		t.Fatalf("summary: %s", rr.Body)
	}
	// Ben sees his own rating.
	sum = decodeJSON[RatingSummary](t, ben.do("GET", "/api/v1/households/"+hh+"/recipes/"+ck.RecipeId+"/rating-summary", nil, nil))
	if sum.TooFew || sum.AvgTaste == nil || *sum.AvgTaste != 2 || sum.Repeat["no"] != 1 {
		t.Fatalf("own summary: %+v", sum)
	}

	prefs := decodeJSON[MyPreferences](t, ben.do("PUT", "/api/v1/households/"+hh+"/preferences",
		map[string]any{"explicit": []map[string]string{{"kind": "tag", "key": "scharf", "value": "dislike"}}}, nil))
	if len(prefs.Explicit) != 1 || prefs.Ratings != 1 {
		t.Fatalf("preferences: %+v", prefs)
	}

	base := "/api/v1/households/" + hh + "/recommendations"
	rr = anna.do("GET", base, nil, nil)
	st := decodeJSON[RecommendationSettings](t, rr)
	if st.Mix.Proven != 40 || st.RatedRecipes != 1 || rr.Header().Get("ETag") != `"v0"` {
		t.Fatalf("settings: %+v", st)
	}
	update := map[string]any{"weights": map[string]float64{"satisfaction": 0.4, "fairness": 0.3, "repeat": 0.1, "recency": 0.2, "diversity": 0.5},
		"mix": map[string]int{"proven": 50, "variation": 30, "new": 20}, "threshold": 5, "mixEnabled": true, "minSatisfaction": 0.3}
	if rr := ben.do("PUT", base, update, map[string]string{"If-Match": `"v0"`}); rr.Code != 403 {
		t.Fatalf("member changing settings: %d", rr.Code)
	}
	rr = anna.do("PUT", base, update, map[string]string{"If-Match": `"v0"`})
	if st = decodeJSON[RecommendationSettings](t, rr); rr.Code != 200 || st.Version != 1 || st.Weights.Satisfaction != 0.4 || st.Threshold != 5 {
		t.Fatalf("save: %d %s", rr.Code, rr.Body)
	}
}

func containsAny(s string, subs ...string) bool {
	return slices.ContainsFunc(subs, func(x string) bool { return strings.Contains(s, x) })
}
