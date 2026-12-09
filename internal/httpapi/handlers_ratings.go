// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"strconv"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/RealNerDoe/GoMnom/internal/ranking"
	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func toAPIRating(r storage.Rating) Rating {
	out := Rating{Week: r.Week, Slot: r.Slot, RecipeId: r.RecipeID, RecipeVersion: r.RecipeVersion, Skipped: r.Skipped, UpdatedAt: r.UpdatedAt}
	if r.Taste > 0 {
		out.Taste = &r.Taste
	}
	if r.Effort != "" {
		e := Effort(r.Effort)
		out.Effort = &e
	}
	if r.Repeat != "" {
		w := RepeatWish(r.Repeat)
		out.Repeat = &w
	}
	if r.Comment != "" {
		out.Comment = &r.Comment
	}
	return out
}

func toRatingTask(t service.RatingTask) RatingTask {
	out := RatingTask{Week: t.Week, Slot: t.Slot, Title: t.Title, RecipeId: t.RecipeID, RecipeVersion: t.RecipeVersion, Covers: t.Covers}
	if d, err := time.Parse(time.DateOnly, t.Date); err == nil {
		out.Date = &openapi_types.Date{Time: d}
	}
	if t.Rating != nil {
		r := toAPIRating(*t.Rating)
		out.Rating = &r
	}
	return out
}

func (s *apiServer) ListMyRatings(ctx context.Context, req ListMyRatingsRequestObject) (ListMyRatingsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.deps.Service.Ratings(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	out := MyRatings{Pending: make([]RatingTask, 0, len(v.Pending)), History: make([]RatingTask, 0, len(v.History))}
	for _, t := range v.Pending {
		out.Pending = append(out.Pending, toRatingTask(t))
	}
	for _, t := range v.History {
		out.History = append(out.History, toRatingTask(t))
	}
	return ListMyRatings200JSONResponse(out), nil
}

func (s *apiServer) RateCooking(ctx context.Context, req RateCookingRequestObject) (RateCookingResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	slot, err := strconv.Atoi(req.Slot)
	if err != nil {
		return nil, service.ErrNotFound
	}
	var in service.RatingInput
	b := req.Body
	if b.Taste != nil {
		in.Taste = *b.Taste
	}
	if b.Effort != nil {
		in.Effort = string(*b.Effort)
	}
	if b.Repeat != nil {
		in.Repeat = string(*b.Repeat)
	}
	if b.Comment != nil {
		in.Comment = *b.Comment
	}
	if b.Skip != nil {
		in.Skip = *b.Skip
	}
	r, err := s.deps.Service.RateCooking(ctx, p.User.ID, req.HouseholdId, req.Week, slot, in)
	if err != nil {
		return nil, err
	}
	return RateCooking200JSONResponse(toAPIRating(r)), nil
}

func (s *apiServer) GetRecipeRatingSummary(ctx context.Context, req GetRecipeRatingSummaryRequestObject) (GetRecipeRatingSummaryResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	sum, err := s.deps.Service.RecipeRatingSummary(ctx, p.User.ID, req.HouseholdId, req.RecipeId)
	if err != nil {
		return nil, err
	}
	out := RatingSummary{Count: sum.Count, Effort: sum.Effort, Repeat: sum.Repeat, TooFew: sum.TooFew}
	if sum.AvgTaste > 0 {
		v := float32(sum.AvgTaste)
		out.AvgTaste = &v
	}
	return GetRecipeRatingSummary200JSONResponse(out), nil
}

func toMyPreferences(v service.PreferencesView) MyPreferences {
	out := MyPreferences{Explicit: make([]Preference, 0, len(v.Explicit)), Derived: make([]Affinity, 0, len(v.Derived)), Ratings: v.Ratings}
	for _, p := range v.Explicit {
		out.Explicit = append(out.Explicit, Preference{Kind: PreferenceKind(p.Kind), Key: p.Key, Value: PreferenceValue(p.Value)})
	}
	for _, a := range v.Derived {
		out.Derived = append(out.Derived, Affinity{Kind: AffinityKind(a.Kind), Key: a.Key, Value: float32(a.Value), Count: a.Count,
			Aversion: a.Aversion, Favorite: a.Favorite})
	}
	return out
}

func (s *apiServer) GetMyPreferences(ctx context.Context, req GetMyPreferencesRequestObject) (GetMyPreferencesResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.deps.Service.MyPreferences(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	return GetMyPreferences200JSONResponse(toMyPreferences(v)), nil
}

func (s *apiServer) SetMyPreferences(ctx context.Context, req SetMyPreferencesRequestObject) (SetMyPreferencesResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	prefs := make([]storage.Preference, 0, len(req.Body.Explicit))
	for _, x := range req.Body.Explicit {
		prefs = append(prefs, storage.Preference{Kind: string(x.Kind), Key: x.Key, Value: string(x.Value)})
	}
	v, err := s.deps.Service.SetMyPreferences(ctx, p.User.ID, req.HouseholdId, prefs)
	if err != nil {
		return nil, err
	}
	return SetMyPreferences200JSONResponse(toMyPreferences(v)), nil
}

func (s *apiServer) toRecommendationSettings(ctx context.Context, hh string, st ranking.Settings, version int64) (RecommendationSettings, error) {
	rated, err := s.deps.Service.RatedRecipes(ctx, hh)
	if err != nil {
		return RecommendationSettings{}, err
	}
	w := st.Weights
	return RecommendationSettings{
		Weights: RankingWeights{Satisfaction: float32(w.Satisfaction), Fairness: float32(w.Fairness), Repeat: float32(w.Repeat),
			Recency: float32(w.Recency), Diversity: float32(w.Diversity), Nutrition: new(float32(w.Nutrition))},
		Mix:       RankingMix{Proven: st.Mix.Proven, Variation: st.Mix.Variation, New: st.Mix.New},
		Threshold: st.Threshold, MixEnabled: st.MixEnabled, MinSatisfaction: float32(st.MinSatisfaction), Version: version, RatedRecipes: rated,
	}, nil
}

func (s *apiServer) GetRecommendationSettings(ctx context.Context, req GetRecommendationSettingsRequestObject) (GetRecommendationSettingsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	st, version, err := s.deps.Service.RecommendationSettings(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	out, err := s.toRecommendationSettings(ctx, req.HouseholdId, st, version)
	if err != nil {
		return nil, err
	}
	etag := ETag(version)
	return GetRecommendationSettings200JSONResponse{Body: out, Headers: GetRecommendationSettings200ResponseHeaders{ETag: &etag}}, nil
}

// rounded keeps float32 values from the wire at the precision people typed.
func rounded(v float32) float64 { return float64(int(float64(v)*1000+0.5)) / 1000 }

func (s *apiServer) SetRecommendationSettings(ctx context.Context, req SetRecommendationSettingsRequestObject) (SetRecommendationSettingsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	// An omitted nutrition weight keeps the stored one (clients from before it existed).
	cur, _, err := s.deps.Service.RecommendationSettings(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	nutrition := cur.Weights.Nutrition
	if b.Weights.Nutrition != nil {
		nutrition = rounded(*b.Weights.Nutrition)
	}
	in := ranking.Settings{
		Weights: ranking.Weights{Satisfaction: rounded(b.Weights.Satisfaction), Fairness: rounded(b.Weights.Fairness), Repeat: rounded(b.Weights.Repeat),
			Recency: rounded(b.Weights.Recency), Diversity: rounded(b.Weights.Diversity), Nutrition: nutrition},
		Mix:       ranking.Mix{Proven: b.Mix.Proven, Variation: b.Mix.Variation, New: b.Mix.New},
		Threshold: b.Threshold, MixEnabled: b.MixEnabled, MinSatisfaction: rounded(b.MinSatisfaction),
	}
	st, version, err := s.deps.Service.SetRecommendationSettings(ctx, p.User.ID, req.HouseholdId, precondition(ctx), in)
	if err != nil {
		return nil, err
	}
	out, err := s.toRecommendationSettings(ctx, req.HouseholdId, st, version)
	if err != nil {
		return nil, err
	}
	etag := ETag(version)
	return SetRecommendationSettings200JSONResponse{Body: out, Headers: SetRecommendationSettings200ResponseHeaders{ETag: &etag}}, nil
}
