// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/cycle"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/planner"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
	"github.com/RealNerDoe/GoMnom/internal/ranking"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Rating limits.
const (
	ratingWindow    = 14 * 24 * time.Hour // cookings stay open for rating this long
	maxComment      = 500
	maxPreferences  = 60
	repeatNoWeeks   = 8  // a "no" excludes the recipe this long (5.5)
	ratingRequestAt = 20 // hour of the rating request on the cooking day
)

// ErrNotCooked: a cooking can be rated only once someone marked it cooked.
var ErrNotCooked = errors.New("the dish was not marked as cooked yet")

// RatingTask is a cooking a member may rate, with their rating if any.
type RatingTask struct {
	Week          string
	Slot          int
	Date          string // cooking day
	Title         string
	RecipeID      string
	RecipeVersion int
	Covers        int // days eaten from this cooking (leftovers included)
	Rating        *storage.Rating
}

// RatingsView lists open cookings and the member's history.
type RatingsView struct {
	Pending []RatingTask
	History []RatingTask
}

// cookingOf finds a cooking of a published week and whether the member
// ate it (was not absent on the cooking day).
func (s *Service) cookingOf(ctx context.Context, q storage.Querier, hh, week string, slot int, userID string) (planner.Cooking, string, bool, error) {
	p, err := storage.GetMealPlan(ctx, q, hh, week, 0)
	if err != nil {
		return planner.Cooking{}, "", false, err
	}
	var sp StoredPlan
	if err := json.Unmarshal(p.Plan, &sp); err != nil {
		return planner.Cooking{}, "", false, err
	}
	i := slices.IndexFunc(sp.Cookings, func(c planner.Cooking) bool { return c.Slot.Index == slot })
	if i < 0 {
		return planner.Cooking{}, "", false, ErrNotFound
	}
	ck := sp.Cookings[i]
	day := ck.Slot.Day
	present := !slices.Contains(sp.Absent[day], userID)
	return ck, sp.Dates[day], present, nil
}

// Ratings returns the cookings a member can still rate and their history.
func (s *Service) Ratings(ctx context.Context, userID, hh string) (RatingsView, error) {
	var v RatingsView
	if _, err := s.membership(ctx, s.db.R, hh, userID, household.PermRead); err != nil {
		return v, err
	}
	cooked, err := storage.CookedSince(ctx, s.db.R, hh, s.now().Add(-ratingWindow))
	if err != nil {
		return v, err
	}
	for _, c := range cooked {
		ck, date, present, err := s.cookingOf(ctx, s.db.R, hh, c.Week, c.Slot, userID)
		if errors.Is(err, storage.ErrNotFound) || err == nil && !present {
			continue
		}
		if err != nil {
			return v, err
		}
		if _, err := storage.GetRating(ctx, s.db.R, hh, c.Week, c.Slot, userID); errors.Is(err, storage.ErrNotFound) {
			v.Pending = append(v.Pending, RatingTask{Week: c.Week, Slot: c.Slot, Date: date, Title: ck.Dish.Title, RecipeID: ck.Dish.RecipeID,
				RecipeVersion: ck.Dish.Version, Covers: len(ck.Covers)})
		} else if err != nil {
			return v, err
		}
	}
	history, err := storage.UserRatings(ctx, s.db.R, hh, userID, 50)
	if err != nil {
		return v, err
	}
	for _, r := range history {
		task := RatingTask{Week: r.Week, Slot: r.Slot, RecipeID: r.RecipeID, RecipeVersion: r.RecipeVersion, Rating: &r}
		if ck, date, _, err := s.cookingOf(ctx, s.db.R, hh, r.Week, r.Slot, userID); err == nil {
			task.Title, task.Date, task.Covers = ck.Dish.Title, date, len(ck.Covers)
		} else if title, err := recipeTitle(ctx, s.db.R, r.RecipeID, r.RecipeVersion); err == nil {
			task.Title = title
		}
		v.History = append(v.History, task)
	}
	return v, nil
}

func recipeTitle(ctx context.Context, q storage.Querier, id string, version int) (string, error) {
	v, err := storage.GetRecipeVersion(ctx, q, id, version)
	if err != nil {
		return "", err
	}
	var c recipe.Content
	return c.Title, json.Unmarshal(v.Content, &c)
}

// RatingInput is what a member says after eating; everything optional.
type RatingInput struct {
	Taste   int
	Effort  string
	Repeat  string
	Comment string
	Skip    bool
}

// RateCooking stores a member's rating of a cooking: one per person and
// cooking, so leftover days never count twice. Only members who ate
// (were not absent that day) rate, and only after it was cooked.
func (s *Service) RateCooking(ctx context.Context, userID, hh, week string, slot int, in RatingInput) (storage.Rating, error) {
	var e ValidationError
	if in.Taste != 0 && (in.Taste < 1 || in.Taste > 5) {
		e.Fields = append(e.Fields, FieldError{"/taste", "must be 1 to 5"})
	}
	if in.Effort != "" && !slices.Contains([]string{"easy", "normal", "too_much"}, in.Effort) {
		e.Fields = append(e.Fields, FieldError{"/effort", "must be easy, normal or too_much"})
	}
	if in.Repeat != "" && !slices.Contains([]string{"yes", "maybe", "no"}, in.Repeat) {
		e.Fields = append(e.Fields, FieldError{"/repeat", "must be yes, maybe or no"})
	}
	in.Comment = strings.TrimSpace(in.Comment)
	if len([]rune(in.Comment)) > maxComment {
		e.Fields = append(e.Fields, FieldError{"/comment", fmt.Sprintf("at most %d characters", maxComment)})
	}
	if !in.Skip && in.Taste == 0 && in.Effort == "" && in.Repeat == "" && in.Comment == "" {
		e.Fields = append(e.Fields, FieldError{"", "rate something or skip"})
	}
	var r storage.Rating
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, hh, userID, household.PermRead); err != nil {
			return err
		}
		if len(e.Fields) > 0 {
			return &e
		}
		cooked, err := storage.CookedSlots(ctx, tx, hh, week)
		if err != nil {
			return err
		}
		if _, ok := cooked[slot]; !ok {
			return ErrNotCooked
		}
		ck, _, present, err := s.cookingOf(ctx, tx, hh, week, slot, userID)
		if err != nil {
			return err
		}
		if !present {
			return invalid("", "you were away that day")
		}
		r = storage.Rating{HouseholdID: hh, Week: week, Slot: slot, UserID: userID, RecipeID: ck.Dish.RecipeID, RecipeVersion: ck.Dish.Version,
			Taste: in.Taste, Effort: in.Effort, Repeat: in.Repeat, Comment: in.Comment, Skipped: in.Skip}
		if in.Skip {
			r.Taste, r.Effort, r.Repeat, r.Comment = 0, "", "", ""
		}
		if err := storage.SaveRating(ctx, tx, r, s.now()); err != nil {
			return err
		}
		r, err = storage.GetRating(ctx, tx, hh, week, slot, userID)
		return err
	})
	return r, err
}

// RatingSummary aggregates a recipe's ratings without names or comments.
type RatingSummary struct {
	Count    int
	AvgTaste float64 // 0 without taste ratings
	Effort   map[string]int
	Repeat   map[string]int
	// TooFew hides the values: fewer than MinSummaryRaters other people
	// rated, so the average would give their private ratings away.
	TooFew bool
}

// MinSummaryRaters is how many different people must have rated before
// the household sees averages and counts per answer (audit finding L5).
const MinSummaryRaters = 3

// RecipeRatingSummary returns what the household thinks of a recipe.
func (s *Service) RecipeRatingSummary(ctx context.Context, userID, hh, recipeID string) (RatingSummary, error) {
	sum := RatingSummary{Effort: map[string]int{}, Repeat: map[string]int{}}
	if _, err := s.membership(ctx, s.db.R, hh, userID, household.PermRead); err != nil {
		return sum, err
	}
	if _, err := storage.GetRecipe(ctx, s.db.R, hh, recipeID, ""); err != nil {
		return sum, err
	}
	ratings, err := storage.RecipeRatings(ctx, s.db.R, hh, recipeID)
	if err != nil {
		return sum, err
	}
	raters := map[string]bool{}
	for _, r := range ratings {
		raters[r.UserID] = true
	}
	// Only the viewer's own ratings reveal nothing to them; otherwise the
	// values need enough people to stay anonymous.
	onlyOwn := len(raters) == 1 && raters[userID]
	if len(raters) < MinSummaryRaters && !onlyOwn {
		sum.Count, sum.TooFew = len(ratings), true
		return sum, nil
	}
	tastes := 0
	for _, r := range ratings {
		sum.Count++
		if r.Taste > 0 {
			sum.AvgTaste += float64(r.Taste)
			tastes++
		}
		if r.Effort != "" {
			sum.Effort[r.Effort]++
		}
		if r.Repeat != "" {
			sum.Repeat[r.Repeat]++
		}
	}
	if tastes > 0 {
		sum.AvgTaste = float64(int(sum.AvgTaste/float64(tastes)*10+0.5)) / 10
	}
	return sum, nil
}

// ---- preferences ---------------------------------------------------------

// Affinity is a derived value: how a member rated dishes with a tag,
// ingredient or device. Small samples stay near neutral.
type Affinity struct {
	Kind  string // tag, ingredient, device, effort
	Key   string
	Value float64 // 0..1, 0.5 neutral
	Count int
	// Aversion and Favorite need several ratings; one low rating is not
	// an aversion.
	Aversion bool
	Favorite bool
}

// Derived thresholds.
const (
	aversionMinRatings = 3
	aversionBelow      = 0.35
	favoriteMinRatings = 2
	favoriteFrom       = 0.7
)

// PreferencesView is a member's explicit and derived preferences.
type PreferencesView struct {
	Explicit []storage.Preference
	Derived  []Affinity
	Ratings  int
}

// MyPreferences returns explicit preferences and what the ratings say.
func (s *Service) MyPreferences(ctx context.Context, userID, hh string) (PreferencesView, error) {
	var v PreferencesView
	if _, err := s.membership(ctx, s.db.R, hh, userID, household.PermRead); err != nil {
		return v, err
	}
	explicit, err := storage.MemberPreferences(ctx, s.db.R, hh, userID)
	if err != nil {
		return v, err
	}
	v.Explicit = nonNil(explicit[userID])
	ratings, err := storage.UserRatings(ctx, s.db.R, hh, userID, 1000)
	if err != nil {
		return v, err
	}
	v.Derived, v.Ratings, err = derive(ctx, s.db.R, ratings)
	return v, err
}

// derive computes affinities from ratings with taste.
func derive(ctx context.Context, q storage.Querier, ratings []storage.Rating) ([]Affinity, int, error) {
	tastes := map[[2]string][]int{}
	n := 0
	contents := map[string]recipe.Content{}
	for _, r := range ratings {
		if r.Taste == 0 {
			continue
		}
		n++
		key := fmt.Sprintf("%s@%d", r.RecipeID, r.RecipeVersion)
		c, ok := contents[key]
		if !ok {
			v, err := storage.GetRecipeVersion(ctx, q, r.RecipeID, r.RecipeVersion)
			if err != nil {
				continue
			}
			if err := json.Unmarshal(v.Content, &c); err != nil {
				return nil, 0, err
			}
			contents[key] = c
		}
		add := func(kind, k string) {
			tastes[[2]string{kind, k}] = append(tastes[[2]string{kind, k}], r.Taste)
		}
		for _, t := range c.Tags {
			add("tag", t)
		}
		seen := map[string]bool{}
		for _, l := range c.Ingredients {
			if l.IngredientID != "" && !seen[l.IngredientID] {
				seen[l.IngredientID] = true
				add("ingredient", l.IngredientID)
			}
		}
		for _, d := range c.Devices {
			add("device", d)
		}
		if r.Effort != "" {
			add("effort", r.Effort)
		}
	}
	out := make([]Affinity, 0, len(tastes))
	for k, ts := range tastes {
		v := ranking.Smoothed(ts)
		out = append(out, Affinity{Kind: k[0], Key: k[1], Value: float64(int(v*100+0.5)) / 100, Count: len(ts),
			Aversion: len(ts) >= aversionMinRatings && v < aversionBelow, Favorite: len(ts) >= favoriteMinRatings && v >= favoriteFrom})
	}
	slices.SortFunc(out, func(a, b Affinity) int {
		if a.Kind != b.Kind {
			return strings.Compare(a.Kind, b.Kind)
		}
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.Key, b.Key)
	})
	return out, n, nil
}

// SetMyPreferences replaces a member's explicit likes and dislikes. They
// influence the ranking softly; allergies and diets stay hard rules.
func (s *Service) SetMyPreferences(ctx context.Context, userID, hh string, prefs []storage.Preference) (PreferencesView, error) {
	var e ValidationError
	if len(prefs) > maxPreferences {
		e.Fields = append(e.Fields, FieldError{"/explicit", fmt.Sprintf("at most %d entries", maxPreferences)})
	}
	seen := map[string]bool{}
	for i, p := range prefs {
		p.Key = strings.TrimSpace(strings.ToLower(p.Key))
		prefs[i] = p
		field := fmt.Sprintf("/explicit/%d", i)
		switch {
		case p.Kind != "tag" && p.Kind != "ingredient":
			e.Fields = append(e.Fields, FieldError{field + "/kind", "must be tag or ingredient"})
		case p.Value != "like" && p.Value != "dislike":
			e.Fields = append(e.Fields, FieldError{field + "/value", "must be like or dislike"})
		case p.Key == "" || len(p.Key) > 60:
			e.Fields = append(e.Fields, FieldError{field + "/key", "must be 1 to 60 characters"})
		case seen[p.Kind+":"+p.Key]:
			e.Fields = append(e.Fields, FieldError{field + "/key", "listed twice"})
		}
		seen[p.Kind+":"+p.Key] = true
	}
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, hh, userID, household.PermRead); err != nil {
			return err
		}
		if len(e.Fields) > 0 {
			return &e
		}
		if lookup, err := lookupFor(ctx, tx, hh); err != nil {
			return err
		} else {
			for i, p := range prefs {
				if _, ok := lookup(p.Key); p.Kind == "ingredient" && !ok {
					return invalid(fmt.Sprintf("/explicit/%d/key", i), "unknown ingredient")
				}
			}
		}
		return storage.ReplacePreferences(ctx, tx, hh, userID, prefs, s.now())
	})
	if err != nil {
		return PreferencesView{}, err
	}
	return s.MyPreferences(ctx, userID, hh)
}

// ---- recommendation settings ------------------------------------------

func loadRecommendationSettings(ctx context.Context, q storage.Querier, hh string) (ranking.Settings, int64, error) {
	raw, version, err := storage.GetRecommendationSettings(ctx, q, hh)
	s := ranking.Defaults()
	if err != nil || raw == nil {
		return s, version, err
	}
	return s, version, json.Unmarshal(raw, &s)
}

// RecommendationSettings returns the household's ranking settings.
func (s *Service) RecommendationSettings(ctx context.Context, userID, hh string) (ranking.Settings, int64, error) {
	if _, err := s.membership(ctx, s.db.R, hh, userID, household.PermRead); err != nil {
		return ranking.Settings{}, 0, err
	}
	return loadRecommendationSettings(ctx, s.db.R, hh)
}

// SetRecommendationSettings changes weights, mix and threshold (owners
// and admins). Each save is a new version.
func (s *Service) SetRecommendationSettings(ctx context.Context, userID, hh string, pre Precondition, in ranking.Settings) (ranking.Settings, int64, error) {
	var e ValidationError
	for field, w := range map[string]float64{"satisfaction": in.Weights.Satisfaction, "fairness": in.Weights.Fairness, "repeat": in.Weights.Repeat,
		"recency": in.Weights.Recency, "diversity": in.Weights.Diversity, "nutrition": in.Weights.Nutrition} {
		if w < 0 || w > 1 {
			e.Fields = append(e.Fields, FieldError{"/weights/" + field, "must be between 0 and 1"})
		}
	}
	if in.Mix.Proven < 0 || in.Mix.Variation < 0 || in.Mix.New < 0 || in.Mix.Proven+in.Mix.Variation+in.Mix.New != 100 {
		e.Fields = append(e.Fields, FieldError{"/mix", "shares must be at least 0 and add up to 100"})
	}
	if in.Threshold < 0 || in.Threshold > 200 {
		e.Fields = append(e.Fields, FieldError{"/threshold", "must be between 0 and 200"})
	}
	if in.MinSatisfaction < 0 || in.MinSatisfaction > 1 {
		e.Fields = append(e.Fields, FieldError{"/minSatisfaction", "must be between 0 and 1"})
	}
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, hh, userID, household.PermUpdateProfile); err != nil {
			return err
		}
		if len(e.Fields) > 0 {
			return &e
		}
		_, version, err := loadRecommendationSettings(ctx, tx, hh)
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
		if err := storage.SaveRecommendationSettings(ctx, tx, hh, raw, version, userID, now); err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return ErrVersionMismatch
			}
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: hh, ActorUserID: userID, Action: "recommendations.settings_changed",
			TargetType: "household", TargetID: hh, Details: map[string]any{"settings": in}, CreatedAt: now})
	})
	if err != nil {
		return ranking.Settings{}, 0, err
	}
	return loadRecommendationSettings(ctx, s.db.R, hh)
}

// ---- feeding the ranking and the AI -----------------------------------

// weeksBetween counts ISO weeks from a to b (b later); -1 if unknown.
func weeksBetween(a, b string) int {
	wa, err1 := cycle.ParseWeek(a)
	wb, err2 := cycle.ParseWeek(b)
	if err1 != nil || err2 != nil {
		return -1
	}
	return int(wb.Start(time.UTC).Sub(wa.Start(time.UTC)).Hours()/24) / 7
}

// mainIngredient is the heaviest mass line, else the first mapped one.
func mainIngredient(c recipe.Content) string {
	best, bestAmount := "", -1.0
	for _, l := range c.Ingredients {
		if l.IngredientID == "" {
			continue
		}
		if best == "" {
			best = l.IngredientID
		}
		if l.Unit != quantity.Gram && l.Unit != quantity.Kilogram {
			continue
		}
		q, err := quantity.New(l.Amount, l.Unit)
		if err != nil {
			continue
		}
		f, _ := q.Amount.Float64()
		if l.Unit == quantity.Kilogram {
			f *= 1000
		}
		if f > bestAmount {
			best, bestAmount = l.IngredientID, f
		}
	}
	return best
}

// rankingData is the household's feedback for the archive selection.
type rankingData struct {
	tastes   map[string]map[string][]int  // recipe → member → tastes
	repeat   map[string]map[string]string // recipe → member → latest wish
	repeatNo map[string]bool              // recipes with a "no" in the last weeks
	rated    int                          // recipes with a taste rating
	prefs    map[string][]storage.Preference
}

func loadRankingData(ctx context.Context, q storage.Querier, hh, week string) (rankingData, error) {
	d := rankingData{tastes: map[string]map[string][]int{}, repeat: map[string]map[string]string{}, repeatNo: map[string]bool{}}
	ratings, err := storage.HouseholdRatings(ctx, q, hh)
	if err != nil {
		return d, err
	}
	for _, r := range ratings { // ordered by week: later wishes win
		if r.Taste > 0 {
			if d.tastes[r.RecipeID] == nil {
				d.tastes[r.RecipeID] = map[string][]int{}
			}
			d.tastes[r.RecipeID][r.UserID] = append(d.tastes[r.RecipeID][r.UserID], r.Taste)
		}
		if r.Repeat != "" {
			if d.repeat[r.RecipeID] == nil {
				d.repeat[r.RecipeID] = map[string]string{}
			}
			d.repeat[r.RecipeID][r.UserID] = r.Repeat
			if w := weeksBetween(r.Week, week); r.Repeat == "no" && w >= 0 && w <= repeatNoWeeks {
				d.repeatNo[r.RecipeID] = true
			}
		}
	}
	d.rated = len(d.tastes)
	d.prefs, err = storage.MemberPreferences(ctx, q, hh, "")
	return d, err
}

// matches reports whether a member's explicit preferences hit a recipe.
func matches(prefs []storage.Preference, c recipe.Content, value string) bool {
	for _, p := range prefs {
		if p.Value != value {
			continue
		}
		if p.Kind == "tag" && slices.Contains(c.Tags, p.Key) {
			return true
		}
		if p.Kind == "ingredient" && slices.ContainsFunc(c.Ingredients, func(l recipe.Line) bool { return l.IngredientID == p.Key }) {
			return true
		}
	}
	return false
}

// Explanation is stored with an archive proposal ("suggested because …").
type Explanation struct {
	Bucket string        `json:"bucket"`
	Terms  ranking.Terms `json:"terms"`
}

// Feedback is the household's aggregated feedback for generation: no
// member names, no comments.
type Feedback struct {
	RatedRecipes int      `json:"ratedRecipes"`
	Liked        []string `json:"liked"`       // titles rated well
	Disliked     []string `json:"disliked"`    // titles rated poorly
	NoRepeat     []string `json:"noRepeat"`    // titles someone does not want again soon
	LikedTags    []string `json:"likedTags"`   // tags of well-rated dishes
	AvoidedTags  []string `json:"avoidedTags"` // tags of poorly rated dishes
}

func feedbackFor(ctx context.Context, q storage.Querier, hh, week string) (Feedback, error) {
	f := Feedback{Liked: []string{}, Disliked: []string{}, NoRepeat: []string{}, LikedTags: []string{}, AvoidedTags: []string{}}
	d, err := loadRankingData(ctx, q, hh, week)
	if err != nil {
		return f, err
	}
	f.RatedRecipes = d.rated
	tagTastes := map[string][]int{}
	ids := make([]string, 0, len(d.tastes))
	for id := range d.tastes {
		ids = append(ids, id)
	}
	for id := range d.repeatNo {
		if d.tastes[id] == nil {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		r, err := storage.GetRecipe(ctx, q, hh, id, "")
		if err != nil {
			continue
		}
		var all []int
		for _, ts := range d.tastes[id] {
			all = append(all, ts...)
		}
		v, err := storage.GetRecipeVersion(ctx, q, id, r.CurrentVersion)
		var c recipe.Content
		if err == nil {
			_ = json.Unmarshal(v.Content, &c)
		}
		if len(all) > 0 {
			s := ranking.Smoothed(all)
			switch {
			case s >= 0.65 && len(f.Liked) < 20:
				f.Liked = append(f.Liked, r.Title)
			case s <= 0.4 && len(f.Disliked) < 20:
				f.Disliked = append(f.Disliked, r.Title)
			}
			for _, t := range c.Tags {
				tagTastes[t] = append(tagTastes[t], all...)
			}
		}
		if d.repeatNo[id] {
			f.NoRepeat = append(f.NoRepeat, r.Title)
		}
	}
	tags := make([]string, 0, len(tagTastes))
	for t := range tagTastes {
		tags = append(tags, t)
	}
	slices.Sort(tags)
	for _, t := range tags {
		ts := tagTastes[t]
		if len(ts) < aversionMinRatings {
			continue // a single rating says little about a whole style
		}
		switch s := ranking.Smoothed(ts); {
		case s >= favoriteFrom:
			f.LikedTags = append(f.LikedTags, t)
		case s < aversionBelow:
			f.AvoidedTags = append(f.AvoidedTags, t)
		}
	}
	return f, nil
}

// requestRating schedules the rating request for a cooking: at 20:00 on
// the cooking day (or now, if later) to the members who were there.
func (s *Service) requestRating(ctx context.Context, tx *sql.Tx, hh, week string, ck planner.Cooking, date string, absent []string, now time.Time) error {
	_, loc, err := s.loadHousehold(ctx, tx, hh)
	if err != nil {
		return err
	}
	day, err := time.ParseInLocation(time.DateOnly, date, loc)
	if err != nil {
		return err
	}
	notBefore := time.Date(day.Year(), day.Month(), day.Day(), ratingRequestAt, 0, 0, 0, loc)
	if notBefore.Before(now) {
		notBefore = now
	}
	members, err := storage.ListMembers(ctx, tx, hh)
	if err != nil {
		return err
	}
	var present []string
	for _, m := range members {
		if !slices.Contains(absent, m.UserID) {
			present = append(present, m.UserID)
		}
	}
	if len(present) == 0 {
		return nil
	}
	_, err = storage.InsertOutboxOnce(ctx, tx, hh, "rating.requested", fmt.Sprintf("rate:%s:%s:%d", hh, week, ck.Slot.Index),
		map[string]any{"week": week, "slot": ck.Slot.Index, "notBefore": notBefore.UTC(), "userIds": present}, now)
	return err
}

// RatedRecipes counts the different recipes the household rated.
func (s *Service) RatedRecipes(ctx context.Context, hh string) (int, error) {
	var n int
	err := s.db.R.QueryRowContext(ctx, `SELECT count(DISTINCT recipe_id) FROM ratings WHERE household_id = ? AND taste IS NOT NULL`, hh).Scan(&n)
	return n, err
}
