// SPDX-License-Identifier: MPL-2.0

package ranking

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"
)

type seeded struct{ r *rand.Rand }

func (s seeded) Float64() float64 { return s.r.Float64() }

func newRand(seed uint64) seeded { return seeded{rand.New(rand.NewPCG(seed, seed+1))} }

var allTags = []string{"pasta", "curry", "suppe", "ofen", "salat", "asiatisch", "eintopf", "bowl"}

// randomInput builds an archive where some recipes are rated by some
// members.
func randomInput(r *rand.Rand, members []string, rated int) Input {
	var cands []Candidate
	for i := range 30 + r.IntN(20) {
		c := Candidate{RecipeID: fmt.Sprintf("r%02d", i), Version: 1, Batch: r.IntN(3) == 0, WeeksSince: r.IntN(20) - 1,
			Tags: []string{allTags[r.IntN(len(allTags))]}, Main: fmt.Sprintf("ing%d", r.IntN(6)),
			Taste: map[string][]int{}, Repeat: map[string]string{}}
		if i < rated {
			for _, m := range members {
				if r.IntN(4) > 0 {
					c.Taste[m] = []int{1 + r.IntN(5), 1 + r.IntN(5)}
				}
			}
		}
		cands = append(cands, c)
	}
	return Input{Members: members, Candidates: cands, Quota: map[string]int{"single": 6, "batch": 4}, RatedRecipes: rated, Settings: Defaults()}
}

func TestRankIsDeterministicPerSeed(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 50 {
		in := randomInput(r, []string{"a", "b", "c"}, r.IntN(20))
		first := Rank(in, newRand(uint64(i)))
		if second := Rank(in, newRand(uint64(i))); !reflect.DeepEqual(first, second) {
			t.Fatalf("seed %d gave different results", i)
		}
	}
}

// Property: whenever enough candidates satisfy every member, no pick
// leaves a member below the fairness floor.
func TestRankIsFairToEveryMember(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	members := []string{"a", "b", "c"}
	checked := 0
	for i := range 200 {
		in := randomInput(r, members, 15+r.IntN(15))
		fair := map[string]int{}
		for _, c := range in.Candidates {
			cc := c
			tm := terms(&cc, members, in.Settings.Weights, in.NutritionTarget)
			if tm.Fairness >= in.Settings.MinSatisfaction {
				fair["single"]++
				if c.Batch {
					fair["batch"]++
				}
			}
		}
		if fair["batch"] < in.Quota["batch"] || fair["single"] < in.Quota["single"]+in.Quota["batch"] {
			continue // not enough fair candidates: the floor is lifted by design
		}
		checked++
		for class, picks := range Rank(in, newRand(uint64(i))) {
			for _, p := range picks {
				if p.Terms.Fairness < in.Settings.MinSatisfaction {
					t.Fatalf("run %d: %s pick %s leaves a member at %.2f", i, class, p.RecipeID, p.Terms.Fairness)
				}
			}
		}
	}
	if checked < 100 {
		t.Fatalf("only %d runs checked", checked)
	}
}

func TestMixKeepsShares(t *testing.T) {
	// Enough recipes in every bucket: the shares hold exactly (largest
	// remainder per class).
	var cands []Candidate
	for i := range 60 {
		c := Candidate{RecipeID: fmt.Sprintf("r%02d", i), Version: 1, WeeksSince: -1, Batch: true, Taste: map[string][]int{}}
		switch {
		case i < 20: // proven: rated 5 by everyone, tag "a"
			c.Tags, c.Main, c.Taste["m"] = []string{"a"}, "x", []int{5, 5, 5}
		case i < 40: // variation: unrated, shares the tag
			c.Tags, c.Main = []string{"a"}, fmt.Sprint("v", i)
		default: // new: unrelated
			c.Tags, c.Main = []string{fmt.Sprint("t", i)}, fmt.Sprint("n", i)
		}
		cands = append(cands, c)
	}
	in := Input{Members: []string{"m"}, Candidates: cands, Quota: map[string]int{"single": 5, "batch": 5}, RatedRecipes: 20, Settings: Defaults()}
	in.Settings.Weights.Diversity = 0
	for seed := range 20 {
		for class, picks := range Rank(in, newRand(uint64(seed))) {
			count := map[string]int{}
			for _, p := range picks {
				count[p.Bucket]++
			}
			if count[BucketProven] != 2 || count[BucketVariation] != 2 || count[BucketNew] != 1 {
				t.Fatalf("seed %d %s: %v", seed, class, count)
			}
		}
	}
	// Below the threshold: cold start, evenly drawn.
	in.RatedRecipes = 7
	for _, picks := range Rank(in, newRand(1)) {
		for _, p := range picks {
			if p.Bucket != BucketColdStart {
				t.Fatalf("cold start: %+v", p)
			}
		}
	}
	// A bucket that runs short is filled from the others.
	in.RatedRecipes = 20
	in.Candidates = cands[20:]
	if picks := Rank(in, newRand(1)); len(picks["single"]) != 5 || len(picks["batch"]) != 5 {
		t.Fatalf("short bucket: %v", picks)
	}
}

func TestBucketQuota(t *testing.T) {
	for n, want := range map[int][3]int{1: {1, 0, 0}, 2: {1, 1, 0}, 3: {1, 1, 1}, 5: {2, 2, 1}, 10: {4, 4, 2}, 7: {3, 3, 1}} {
		q := bucketQuota(n, Defaults().Mix)
		if got := [3]int{q[0].n, q[1].n, q[2].n}; got != want {
			t.Errorf("n=%d: %v, want %v", n, got, want)
		}
	}
}

func TestSmoothingAndExplanation(t *testing.T) {
	if s := Smoothed(nil); s != 0.5 {
		t.Fatalf("neutral prior: %v", s)
	}
	// One bad rating moves the value, but far less than its own 0.
	if s := Smoothed([]int{1}); s < 0.3 {
		t.Fatalf("a single 1 weighs too much: %v", s)
	}
	c := Candidate{RecipeID: "x", WeeksSince: 6, Taste: map[string][]int{"a": {5, 5}, "b": {2}}, Repeat: map[string]string{"a": "yes", "b": "no"}}
	tm := terms(&c, []string{"a", "b"}, Defaults().Weights, false)
	if tm.Fairness >= tm.Satisfaction || tm.Repeat != 0.5 || tm.Recency != 0.5 || tm.Ratings != 3 || tm.Score <= 0 {
		t.Fatalf("terms: %+v", tm)
	}
}

func TestNutritionTerm(t *testing.T) {
	w := Defaults().Weights
	good, bad := 0.9, 0.1
	base := func(fit *float64) Candidate {
		return Candidate{RecipeID: "x", WeeksSince: -1, NutritionFit: fit}
	}
	off := base(&good)
	plain := terms(&off, nil, w, false)
	if plain.Nutrition != nil {
		t.Fatalf("target off must not add a term: %+v", plain)
	}
	g, b, u := base(&good), base(&bad), base(nil)
	tg, tb, tu := terms(&g, nil, w, true), terms(&b, nil, w, true), terms(&u, nil, w, true)
	if tg.Nutrition == nil || *tg.Nutrition != 0.9 || tu.Nutrition != nil {
		t.Fatalf("terms: %+v %+v", tg, tu)
	}
	// Unknown nutrition is neutral: between a good and a bad fit.
	if !(tg.Score > tu.Score && tu.Score > tb.Score) {
		t.Fatalf("scores: good %v unknown %v bad %v", tg.Score, tu.Score, tb.Score)
	}
	if d := tg.Score - plain.Score; d < 0.134 || d > 0.136 {
		t.Fatalf("weight 0.15 × 0.9 expected, got %v", d)
	}
}
