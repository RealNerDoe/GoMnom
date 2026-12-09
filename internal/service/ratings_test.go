// SPDX-License-Identifier: MPL-2.0

package service

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/notify"
	"github.com/RealNerDoe/GoMnom/internal/planner"
	"github.com/RealNerDoe/GoMnom/internal/ranking"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// batchCooking returns the first cooking that covers several days.
func batchCooking(t *testing.T, p PlanView) planner.Cooking {
	t.Helper()
	for _, ck := range p.Content.Cookings {
		if len(ck.Covers) > 1 {
			return ck
		}
	}
	t.Fatal("no batch cooking")
	return planner.Cooking{}
}

func TestRatingsAfterCooking(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	push, _ := e.enableNotify("", true)
	owner, member := e.members[0], e.members[1]
	e.device(owner, "https://push.example.org/owner")
	e.device(member, "https://push.example.org/member")
	e.publish()
	p := e.plan(0)
	batch := batchCooking(t, p)
	date := p.Content.Dates[batch.Slot.Day]
	// The member is away on the cooking day: they cannot rate it.
	if err := e.svc.SetAbsence(e.ctx, member, e.hh, date, true); err != nil {
		t.Fatal(err)
	}

	if _, err := e.svc.RateCooking(e.ctx, owner, e.hh, week, batch.Slot.Index, RatingInput{Taste: 5}); !errors.Is(err, ErrNotCooked) {
		t.Fatalf("rating before cooking: %v", err)
	}
	e.clock.Set(at(2026, 12, 14, 18, 0)) // Monday of the plan week
	e.notifyOnce()                       // earlier events
	before := push.count()
	if err := e.svc.MarkCooked(e.ctx, owner, e.hh, week, batch.Slot.Index); err != nil {
		t.Fatal(err)
	}
	// The request waits until 20:00 and goes only to who ate.
	if e.notifyOnce(); push.count() != before {
		t.Fatalf("rating request before 20:00: %d", push.count()-before)
	}
	e.clock.Set(at(2026, 12, 14, 20, 0))
	e.notifyOnce()
	reqs := e.deliveries(notify.EventRatingRequested)
	if len(reqs) != 1 || reqs[0].UserID != owner || reqs[0].Path != "/ratings" || push.count() != before+1 {
		t.Fatalf("rating requests: %+v", reqs)
	}

	v, err := e.svc.Ratings(e.ctx, owner, e.hh)
	if err != nil || len(v.Pending) != 1 || v.Pending[0].Covers < 2 {
		t.Fatalf("pending: %v %+v", err, v.Pending)
	}
	if mv, _ := e.svc.Ratings(e.ctx, member, e.hh); len(mv.Pending) != 0 {
		t.Fatalf("absent member may rate: %+v", mv.Pending)
	}
	if _, err := e.svc.RateCooking(e.ctx, member, e.hh, week, batch.Slot.Index, RatingInput{Taste: 1}); err == nil {
		t.Fatal("absent member rated")
	}
	if _, err := e.svc.RateCooking(e.ctx, owner, e.hh, week, batch.Slot.Index, RatingInput{Taste: 9}); err == nil {
		t.Fatal("taste 9 accepted")
	}
	r, err := e.svc.RateCooking(e.ctx, owner, e.hh, week, batch.Slot.Index, RatingInput{Taste: 4, Effort: "normal", Repeat: "yes", Comment: " lecker "})
	if err != nil || r.Taste != 4 || r.Comment != "lecker" {
		t.Fatalf("rate: %v %+v", err, r)
	}
	// Changing it, also on a leftover day, keeps one rating per batch.
	e.clock.Set(at(2026, 12, 15, 19, 0))
	if _, err := e.svc.RateCooking(e.ctx, owner, e.hh, week, batch.Slot.Index, RatingInput{Taste: 5, Repeat: "yes"}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.db.R.QueryRowContext(e.ctx, `SELECT count(*) FROM ratings`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d ratings for one batch", n)
	}
	sum, err := e.svc.RecipeRatingSummary(e.ctx, owner, e.hh, batch.Dish.RecipeID)
	if err != nil || sum.Count != 1 || sum.TooFew || sum.AvgTaste != 5 || sum.Repeat["yes"] != 1 {
		t.Fatalf("own summary: %v %+v", err, sum)
	}
	// Another member would learn the owner's rating: hidden below three raters.
	if sum, err = e.svc.RecipeRatingSummary(e.ctx, member, e.hh, batch.Dish.RecipeID); err != nil || !sum.TooFew || sum.AvgTaste != 0 || len(sum.Repeat) != 0 {
		t.Fatalf("summary for others: %v %+v", err, sum)
	}
	if v, _ = e.svc.Ratings(e.ctx, owner, e.hh); len(v.Pending) != 0 || len(v.History) != 1 || v.History[0].Rating.Comment != "" {
		t.Fatalf("after rating: %+v", v)
	}
}

func (e *cycleEnv) rate(user, recipeID, week string, slot, taste int, repeat string) {
	e.t.Helper()
	r, err := storage.GetRecipe(e.ctx, e.db.R, e.hh, recipeID, "")
	if err != nil {
		e.t.Fatal(err)
	}
	if err := storage.SaveRating(e.ctx, e.db.W, storage.Rating{HouseholdID: e.hh, Week: week, Slot: slot, UserID: user, RecipeID: recipeID,
		RecipeVersion: r.CurrentVersion, Taste: taste, Repeat: repeat}, e.clock.Now()); err != nil {
		e.t.Fatal(err)
	}
}

// eligibleArchive proposes every eligible recipe in a rolled-back
// transaction and returns their IDs.
func (e *cycleEnv) eligibleArchive() []string {
	e.t.Helper()
	c := e.cycle(week)
	var ids []string
	rollback := errors.New("rollback")
	err := e.db.WithTx(e.ctx, func(tx *sql.Tx) error {
		if err := e.svc.fillFromArchive(e.ctx, tx, c, nil, map[string]int{"single": 100}, "archive", e.clock.Now()); err != nil {
			return err
		}
		ps, err := storage.ListProposals(e.ctx, tx, c.ID)
		if err != nil {
			return err
		}
		for _, p := range ps {
			ids = append(ids, p.RecipeID)
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		e.t.Fatal(err)
	}
	return ids
}

func TestRepeatNoExcludesAndFeedback(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.tick(at(2026, 12, 3, 10, 0))
	all := e.eligibleArchive()
	if len(all) < 10 {
		t.Fatalf("archive: %d", len(all))
	}
	no, liked := all[0], all[1]
	e.rate(e.members[0], liked, "2026-W45", 1, 5, "yes")
	e.rate(e.members[1], liked, "2026-W45", 1, 5, "yes")
	e.rate(e.members[1], no, "2026-W49", 2, 3, "no")
	if got := e.eligibleArchive(); slices.Contains(got, no) || !slices.Contains(got, liked) || len(got) != len(all)-1 {
		t.Fatalf("a 'no' must exclude %s: %d of %d", no, len(got), len(all))
	}

	// The next generation gets the feedback, without names or comments.
	in, err := e.svc.generateInput(e.ctx, e.db.R, e.cycle(week), 2)
	if err != nil {
		t.Fatal(err)
	}
	likedTitle, _ := storage.GetRecipe(e.ctx, e.db.R, e.hh, liked, "")
	noTitle, _ := storage.GetRecipe(e.ctx, e.db.R, e.hh, no, "")
	if in.Feedback.RatedRecipes != 2 || !slices.Contains(in.Feedback.Liked, likedTitle.Title) || !slices.Contains(in.Feedback.NoRepeat, noTitle.Title) {
		t.Fatalf("feedback: %+v", in.Feedback)
	}
	raw, _ := json.Marshal(in.Feedback)
	for _, m := range e.members {
		if strings.Contains(string(raw), m) {
			t.Fatal("feedback names a member")
		}
	}

	// Proposals explain themselves; below the threshold: cold start.
	e.tick(at(2026, 12, 6, 9, 0))
	ps, err := storage.ListProposals(e.ctx, e.db.R, e.cycle(week).ID)
	if err != nil || len(ps) == 0 {
		t.Fatal(err)
	}
	var ex Explanation
	if err := json.Unmarshal(ps[0].Explanation, &ex); err != nil || (ex.Bucket != ranking.BucketColdStart && ex.Bucket != ranking.BucketRecurring) {
		t.Fatalf("explanation: %v %s", err, ps[0].Explanation)
	}
}

func TestPreferencesAndAversion(t *testing.T) {
	e := newCycleEnv(t, 1, true)
	owner := e.members[0]
	e.tick(at(2026, 12, 3, 10, 0))
	ids := e.eligibleArchive()
	// One bad rating is not an aversion against its ingredients.
	e.rate(owner, ids[0], "2026-W40", 1, 1, "")
	v, err := e.svc.MyPreferences(e.ctx, owner, e.hh)
	if err != nil || v.Ratings != 1 || len(v.Derived) == 0 {
		t.Fatalf("derived: %v %+v", err, v)
	}
	for _, a := range v.Derived {
		if a.Aversion {
			t.Fatalf("aversion from one rating: %+v", a)
		}
	}
	// Three low ratings of dishes sharing ingredients are.
	e.rate(owner, ids[0], "2026-W41", 1, 1, "")
	e.rate(owner, ids[0], "2026-W42", 1, 1, "")
	v, _ = e.svc.MyPreferences(e.ctx, owner, e.hh)
	if !slices.ContainsFunc(v.Derived, func(a Affinity) bool { return a.Kind == "ingredient" && a.Aversion }) {
		t.Fatalf("no aversion after three low ratings: %+v", v.Derived)
	}
	// Derived values never change hard rules: allergens stay untouched.
	var allergens string
	_ = e.db.R.QueryRowContext(e.ctx, `SELECT allergens FROM memberships WHERE user_id = ?`, owner).Scan(&allergens)
	if allergens != "[]" && allergens != "" {
		t.Fatalf("allergens changed: %s", allergens)
	}

	if _, err := e.svc.SetMyPreferences(e.ctx, owner, e.hh, []storage.Preference{{Kind: "ingredient", Key: "no_such_thing", Value: "like"}}); err == nil {
		t.Fatal("unknown ingredient accepted")
	}
	v, err = e.svc.SetMyPreferences(e.ctx, owner, e.hh, []storage.Preference{{Kind: "tag", Key: "Curry", Value: "like"}, {Kind: "ingredient", Key: "onion", Value: "dislike"}})
	if err != nil || len(v.Explicit) != 2 || v.Explicit[0].Key != "onion" {
		t.Fatalf("explicit: %v %+v", err, v.Explicit)
	}

	st, version, err := e.svc.RecommendationSettings(e.ctx, owner, e.hh)
	if err != nil || version != 0 || st.Mix.Proven != 40 || st.Threshold != 8 {
		t.Fatalf("defaults: %v %+v", err, st)
	}
	st.Mix = ranking.Mix{Proven: 50, Variation: 30, New: 30}
	if _, _, err := e.svc.SetRecommendationSettings(e.ctx, owner, e.hh, Precondition{Version: 0}, st); err == nil {
		t.Fatal("mix of 110 % accepted")
	}
	st.Mix.New = 20
	if st, version, err = e.svc.SetRecommendationSettings(e.ctx, owner, e.hh, Precondition{Version: 0}, st); err != nil || version != 1 || st.Mix.Proven != 50 {
		t.Fatalf("save: %v %d %+v", err, version, st)
	}
}
