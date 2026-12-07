// SPDX-License-Identifier: MPL-2.0

// Package ranking chooses archive recipes for the weekly vote (Ranking
// V2): a score from smoothed member ratings, the least satisfied member
// (fairness), repeat wishes and time since the last use, a draw that
// favors variety, and a mix of proven recipes, variations and new ones
// once enough has been rated. Hard rules (diets, allergens, appliances,
// recent use, "no" repeat wishes) are applied before; feedback never
// changes them. The result is deterministic for a given random source.
package ranking

import (
	"cmp"
	"math"
	"slices"
)

// Buckets of the mix.
const (
	BucketProven    = "proven"    // rated well before
	BucketVariation = "variation" // similar to a proven recipe
	BucketNew       = "new"       // neither
	BucketColdStart = "cold_start"
	BucketRecurring = "recurring" // due recurring favorite (E18)
)

// Weights of the score terms.
type Weights struct {
	Satisfaction float64 `json:"satisfaction"`
	Fairness     float64 `json:"fairness"`
	Repeat       float64 `json:"repeat"`
	Recency      float64 `json:"recency"`
	Diversity    float64 `json:"diversity"` // penalty per shared tag, device or main ingredient while drawing
	Nutrition    float64 `json:"nutrition"` // fit to the household's energy split, when its target is on
}

// Mix are the shares of proven, variation and new recipes in percent.
type Mix struct {
	Proven    int `json:"proven"`
	Variation int `json:"variation"`
	New       int `json:"new"`
}

// Settings are a household's recommendation settings.
type Settings struct {
	Weights Weights `json:"weights"`
	Mix     Mix     `json:"mix"`
	// Threshold is how many different recipes must be rated before the
	// mix applies; below it a diverse cold start is drawn.
	Threshold  int  `json:"threshold"`
	MixEnabled bool `json:"mixEnabled"`
	// MinSatisfaction (0..1) is the fairness floor: recipes some member
	// rates below it are left out while enough others remain.
	MinSatisfaction float64 `json:"minSatisfaction"`
}

// Defaults (Umsetzungsplan 5.6).
func Defaults() Settings {
	return Settings{
		Weights:   Weights{Satisfaction: 0.35, Fairness: 0.25, Repeat: 0.2, Recency: 0.2, Diversity: 0.5, Nutrition: 0.15},
		Mix:       Mix{Proven: 40, Variation: 40, New: 20},
		Threshold: 8, MixEnabled: true, MinSatisfaction: 0.3,
	}
}

// Prior of the rating smoothing: a neutral 3 of 5 counted twice.
const (
	priorTaste  = 3.0
	priorWeight = 2.0
	provenFloor = 0.6 // smoothed satisfaction from which a rated recipe counts as proven
)

// Candidate is an archive recipe that passed the hard rules.
type Candidate struct {
	RecipeID   string
	Version    int
	Tags       []string
	Devices    []string
	Main       string // main ingredient ID
	Batch      bool
	Due        bool              // recurring favorite that is due
	WeeksSince int               // weeks since the last use; -1 if never used
	Taste      map[string][]int  // member → taste ratings 1..5 of this recipe
	Repeat     map[string]string // member → latest repeat wish: yes, maybe, no
	Likes      map[string]bool   // member → an explicit like matches (tag or ingredient)
	Dislikes   map[string]bool   // member → an explicit dislike matches
	// NutritionFit (0..1) is how well a portion matches the household's
	// energy split; nil if its nutrition is unknown.
	NutritionFit *float64
	everRated    bool
	satisfaction map[string]float64
}

// Terms explain a score; they are shown as "suggested because …".
type Terms struct {
	Satisfaction float64 `json:"satisfaction"`
	Fairness     float64 `json:"fairness"`
	Repeat       float64 `json:"repeat"`
	Recency      float64 `json:"recency"`
	// Nutrition is the fit to the energy split; absent if the target is
	// off or the recipe's nutrition unknown.
	Nutrition *float64 `json:"nutrition,omitempty"`
	Score     float64  `json:"score"`
	Ratings   int      `json:"ratings"`
}

// Pick is a chosen recipe with why.
type Pick struct {
	RecipeID string
	Version  int
	Marked   bool
	Bucket   string
	Terms    Terms
}

// Input of Rank.
type Input struct {
	Members      []string
	Candidates   []Candidate
	Quota        map[string]int // class → number of proposals
	RatedRecipes int            // different recipes the household rated
	Settings     Settings
	// NutritionTarget: the household's target is on, so NutritionFit counts.
	NutritionTarget bool
}

// Random draws a float in [0, 1).
type Random interface {
	Float64() float64
}

// Smoothed returns a member's satisfaction (0..1) from taste ratings,
// pulled towards a neutral 3 so few ratings weigh little.
func Smoothed(tastes []int) float64 {
	sum := 0.0
	for _, t := range tastes {
		sum += float64(t)
	}
	avg := (priorTaste*priorWeight + sum) / (priorWeight + float64(len(tastes)))
	return (avg - 1) / 4
}

func round(v float64) float64 { return math.Round(v*1000) / 1000 }

// terms computes the score terms of a candidate.
func terms(c *Candidate, members []string, w Weights, nutrition bool) Terms {
	var t Terms
	c.satisfaction = map[string]float64{}
	if len(members) == 0 {
		members = []string{""}
	}
	t.Fairness = 1
	repeat := 0.0
	for _, m := range members {
		s := Smoothed(c.Taste[m])
		t.Ratings += len(c.Taste[m])
		// Explicit preferences nudge, they never decide.
		if c.Likes[m] {
			s += 0.1
		}
		if c.Dislikes[m] {
			s -= 0.15
		}
		s = min(max(s, 0), 1)
		c.satisfaction[m] = s
		t.Satisfaction += s
		t.Fairness = min(t.Fairness, s)
		switch c.Repeat[m] {
		case "yes":
			repeat++
		case "no":
		default:
			repeat += 0.5
		}
	}
	n := float64(len(members))
	t.Satisfaction /= n
	t.Repeat = repeat / n
	if c.WeeksSince < 0 {
		t.Recency = 1
	} else {
		t.Recency = min(float64(c.WeeksSince)/12, 1)
	}
	c.everRated = t.Ratings > 0
	t.Score = w.Satisfaction*t.Satisfaction + w.Fairness*t.Fairness + w.Repeat*t.Repeat + w.Recency*t.Recency
	if nutrition {
		// Unknown nutrition counts as neutral: missing data neither helps nor hurts.
		fit := 0.5
		if c.NutritionFit != nil {
			fit = round(*c.NutritionFit)
			t.Nutrition = &fit
		}
		t.Score += w.Nutrition * fit
	}
	t.Satisfaction, t.Fairness, t.Repeat, t.Recency, t.Score = round(t.Satisfaction), round(t.Fairness), round(t.Repeat), round(t.Recency), round(t.Score)
	return t
}

type scored struct {
	c      Candidate
	t      Terms
	bucket string
}

func overlap(a, b scored) int {
	n := 0
	for _, t := range a.c.Tags {
		if slices.Contains(b.c.Tags, t) {
			n++
		}
	}
	for _, d := range a.c.Devices {
		if slices.Contains(b.c.Devices, d) {
			n++
		}
	}
	if a.c.Main != "" && a.c.Main == b.c.Main {
		n += 2
	}
	return n
}

// Rank chooses the proposals per class.
func Rank(in Input, rng Random) map[string][]Pick {
	s := in.Settings
	all := make([]scored, 0, len(in.Candidates))
	for _, c := range in.Candidates {
		t := terms(&c, in.Members, s.Weights, in.NutritionTarget)
		all = append(all, scored{c: c, t: t})
	}
	// Buckets: proven, then what resembles a proven recipe, then the rest.
	var proven []scored
	for i := range all {
		if all[i].c.everRated && all[i].t.Satisfaction >= provenFloor {
			all[i].bucket = BucketProven
			proven = append(proven, all[i])
		}
	}
	for i := range all {
		if all[i].bucket != "" {
			continue
		}
		all[i].bucket = BucketNew
		for _, p := range proven {
			if overlap(all[i], p) > 0 && p.c.RecipeID != all[i].c.RecipeID {
				all[i].bucket = BucketVariation
				break
			}
		}
	}
	// Stable order, so a seeded source gives a stable result.
	slices.SortFunc(all, func(a, b scored) int { return cmp.Compare(a.c.RecipeID, b.c.RecipeID) })
	useMix := s.MixEnabled && in.RatedRecipes >= s.Threshold

	out := map[string][]Pick{}
	taken := map[string]bool{}
	for _, class := range []string{"batch", "single"} {
		n := in.Quota[class]
		var pool []scored
		for _, x := range all {
			if !taken[x.c.RecipeID] && (class == "single" || x.c.Batch) {
				pool = append(pool, x)
			}
		}
		pool = fairnessFloor(pool, n, s.MinSatisfaction)
		var picked []scored
		add := func(x scored, bucket string, marked bool) {
			picked = append(picked, x)
			taken[x.c.RecipeID] = true
			out[class] = append(out[class], Pick{RecipeID: x.c.RecipeID, Version: x.c.Version, Marked: marked, Bucket: bucket, Terms: x.t})
		}
		for _, x := range pool {
			if len(picked) < n && x.c.Due {
				add(x, BucketRecurring, true)
			}
		}
		remaining := func(bucket string) []scored {
			var r []scored
			for _, x := range pool {
				if !taken[x.c.RecipeID] && (bucket == "" || x.bucket == bucket) {
					r = append(r, x)
				}
			}
			return r
		}
		if useMix {
			for _, b := range bucketQuota(n-len(picked), s.Mix) {
				for range b.n {
					x, ok := draw(remaining(b.bucket), picked, s.Weights.Diversity, true, rng)
					if !ok {
						break
					}
					add(x, x.bucket, false)
				}
			}
		}
		// Cold start, or buckets that ran short: a diverse draw over the rest.
		for len(picked) < n {
			x, ok := draw(remaining(""), picked, s.Weights.Diversity, useMix, rng)
			if !ok {
				break
			}
			bucket := BucketColdStart
			if useMix {
				bucket = x.bucket
			}
			add(x, bucket, false)
		}
	}
	return out
}

// fairnessFloor leaves out recipes some member dislikes while at least n
// others remain.
func fairnessFloor(pool []scored, n int, floor float64) []scored {
	var fair []scored
	for _, x := range pool {
		if x.t.Fairness >= floor || x.c.Due {
			fair = append(fair, x)
		}
	}
	if len(fair) >= n {
		return fair
	}
	return pool
}

type quota struct {
	bucket string
	n      int
}

// bucketQuota splits n by the mix with largest remainders.
func bucketQuota(n int, m Mix) []quota {
	shares := []struct {
		bucket string
		pct    int
	}{{BucketProven, m.Proven}, {BucketVariation, m.Variation}, {BucketNew, m.New}}
	total := m.Proven + m.Variation + m.New
	if total <= 0 || n <= 0 {
		return nil
	}
	out := make([]quota, len(shares))
	rest := make([]float64, len(shares))
	assigned := 0
	for i, s := range shares {
		exact := float64(n*s.pct) / float64(total)
		out[i] = quota{s.bucket, int(math.Floor(exact))}
		rest[i] = exact - math.Floor(exact)
		assigned += out[i].n
	}
	for assigned < n {
		best := 0
		for i := range rest {
			if rest[i] > rest[best] {
				best = i
			}
		}
		out[best].n++
		rest[best] = -1
		assigned++
	}
	return out
}

// draw picks one candidate, weighted by score (or evenly in cold start)
// and halved per overlap with what is already picked.
func draw(pool, picked []scored, diversity float64, byScore bool, rng Random) (scored, bool) {
	if len(pool) == 0 {
		return scored{}, false
	}
	weights := make([]float64, len(pool))
	total := 0.0
	for i, x := range pool {
		w := 1.0
		if byScore {
			w = 0.05 + x.t.Score*x.t.Score
		}
		for _, p := range picked {
			w *= math.Pow(1-min(max(diversity, 0), 0.95), float64(overlap(x, p)))
		}
		weights[i] = w
		total += w
	}
	r := rng.Float64() * total
	for i, w := range weights {
		if r < w {
			return pool[i], true
		}
		r -= w
	}
	return pool[len(pool)-1], true
}
