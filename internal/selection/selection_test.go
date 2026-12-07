// SPDX-License-Identifier: MPL-2.0

package selection

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

// seeded is a deterministic RandomSource for tests.
type seeded struct{ r *rand.Rand }

func newSeeded(seed uint64) *seeded {
	return &seeded{rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
}
func (s *seeded) IntN(n int) int { return s.r.IntN(n) }

func ballot(voter string, votes map[string]Vote) Ballot { return Ballot{Voter: voter, Votes: votes} }

var lottery = Rules{TieBreak: Lottery}

func TestClearWinnersNeedNoTieBreak(t *testing.T) {
	cands := []string{"a", "b", "c", "d"}
	ballots := []Ballot{
		ballot("anna", map[string]Vote{"a": Love, "b": Like, "c": Neutral, "d": Dislike}),
		ballot("ben", map[string]Vote{"a": Love, "b": Love, "c": Like}),
		ballot("cleo", map[string]Vote{"a": Like, "b": Like, "c": Neutral, "d": Neutral}),
	}
	d := Select(cands, ballots, 2, DefaultRules, newSeeded(1))
	if !d.Final() || d.Stage != StageNone || !slices.Equal(d.Winners, []string{"a", "b"}) || len(d.Drawn) != 0 {
		t.Fatalf("decision: %+v", d)
	}
	// d is a filler (one dislike) and ranks after c although sums are close.
	if d.Scores[2].ID != "c" || !d.Scores[3].Filler {
		t.Fatalf("ranking: %+v", d.Scores)
	}
}

func TestTieBreakCascade(t *testing.T) {
	// a and b both sum to 2; a's lowest vote is 1, b's is 0 → maximin decides.
	ballots := []Ballot{
		ballot("anna", map[string]Vote{"a": Like, "b": Love, "c": Neutral}),
		ballot("ben", map[string]Vote{"a": Like, "b": Neutral, "c": Neutral}),
	}
	d := Select([]string{"a", "b", "c"}, ballots, 1, lottery, newSeeded(1))
	if d.Stage != StageMaximin || d.Winners[0] != "a" {
		t.Fatalf("maximin: %+v", d)
	}
	// Equal sums and minimum; fewer loves loses: b has a love.
	ballots = []Ballot{
		ballot("anna", map[string]Vote{"a": Like, "b": Love}),
		ballot("ben", map[string]Vote{"a": Like, "b": Neutral}),
		ballot("cleo", map[string]Vote{"a": Neutral, "b": Neutral}),
	}
	d = Select([]string{"a", "b"}, ballots, 1, lottery, newSeeded(1))
	if d.Stage != StageLoves || d.Winners[0] != "b" {
		t.Fatalf("loves: %+v", d)
	}
}

func TestBoundaryTie(t *testing.T) {
	cands := []string{"a", "b", "c", "d"}
	// a is clearly first; b, c and d tie for the second slot.
	votes := map[string]Vote{"a": Love, "b": Like, "c": Like, "d": Like}
	two := []Ballot{ballot("anna", votes), ballot("ben", votes)}
	d := Select(cands, two, 2, DefaultRules, newSeeded(7))
	if !d.Final() || d.Stage != StageLottery || len(d.Winners) != 2 || d.Winners[0] != "a" || len(d.Drawn) != 1 {
		t.Fatalf("two voters draw lots even with runoff rules: %+v", d)
	}
	three := append(two, ballot("cleo", votes))
	d = Select(cands, three, 2, DefaultRules, newSeeded(7))
	if d.Final() || d.Stage != StageRunoff || !slices.Equal(d.Runoff.Fixed, []string{"a"}) || d.Runoff.Pick != 1 || len(d.Runoff.Candidates) != 3 {
		t.Fatalf("runoff from three voters: %+v", d)
	}
	// A tie below the boundary does not matter.
	votes = map[string]Vote{"a": Love, "b": Love, "c": Like, "d": Like}
	d = Select(cands, []Ballot{ballot("anna", votes), ballot("ben", votes), ballot("cleo", votes)}, 2, DefaultRules, newSeeded(7))
	if !d.Final() || d.Stage != StageNone || !slices.Equal(d.Winners, []string{"a", "b"}) {
		t.Fatalf("tie outside the boundary: %+v", d)
	}
}

func TestRunoffKeepsVetosAndResolves(t *testing.T) {
	cands := []string{"a", "b", "c", "x"}
	ballots := []Ballot{
		ballot("anna", map[string]Vote{"a": Like, "b": Like, "c": Like, "x": Love}),
		ballot("ben", map[string]Vote{"a": Like, "b": Like, "c": Like, "x": Veto}),
		ballot("cleo", map[string]Vote{"a": Like, "b": Like, "c": Like, "x": Love}),
	}
	d := Select(cands, ballots, 2, DefaultRules, newSeeded(3))
	if d.Runoff == nil || slices.Contains(d.Runoff.Candidates, "x") || d.Runoff.Pick != 2 {
		t.Fatalf("runoff must not contain the vetoed candidate: %+v", d)
	}
	res := ResolveRunoff(*d.Runoff, []RunoffBallot{
		{Voter: "anna", Picks: []string{"a", "b", "x", "c"}}, // x is not in the runoff; only 2 picks count
		{Voter: "ben", Picks: []string{"a", "c"}},
		{Voter: "cleo", Picks: []string{"a", "a", "b"}}, // duplicates count once
	}, d.Scores, newSeeded(3))
	if !slices.Equal(res.Winners, []string{"a", "b"}) || res.Stage != StageRunoff {
		t.Fatalf("runoff result: %+v", res)
	}
	// A tie in the runoff is drawn.
	res = ResolveRunoff(*d.Runoff, []RunoffBallot{{Voter: "anna", Picks: []string{"a", "b"}}, {Voter: "ben", Picks: []string{"a", "c"}}}, d.Scores, newSeeded(3))
	if len(res.Winners) != 2 || res.Winners[0] != "a" || res.Stage != StageLottery || len(res.Drawn) != 1 {
		t.Fatalf("runoff tie: %+v", res)
	}
}

func TestFillersIncompleteAndFallback(t *testing.T) {
	ballots := []Ballot{ballot("anna", map[string]Vote{"a": Love, "b": Dislike, "c": Veto})}
	d := Select([]string{"a", "b", "c"}, ballots, 2, lottery, newSeeded(1))
	if !slices.Equal(d.Winners, []string{"a", "b"}) || !slices.Equal(d.Fillers, []string{"b"}) || d.Incomplete {
		t.Fatalf("filler: %+v", d)
	}
	d = Select([]string{"a", "b", "c"}, ballots, 3, lottery, newSeeded(1))
	if !d.Incomplete || slices.Contains(d.Winners, "c") || len(d.Winners) != 2 {
		t.Fatalf("incomplete: %+v", d)
	}
	// Nobody voted: drawn among all, marked as fallback (E6).
	d = Select([]string{"a", "b", "c", "d"}, []Ballot{ballot("anna", nil), ballot("ben", map[string]Vote{})}, 2, DefaultRules, newSeeded(1))
	if d.Stage != StageFallback || len(d.Winners) != 2 || !d.Final() {
		t.Fatalf("fallback: %+v", d)
	}
	// A missing vote counts 0 points but is not "neutral".
	d = Select([]string{"a"}, []Ballot{ballot("anna", map[string]Vote{"a": Neutral}), ballot("ben", nil)}, 1, lottery, newSeeded(1))
	if d.Scores[0].Votes != 1 || d.Scores[0].Missing != 1 || d.Scores[0].Sum != 0 {
		t.Fatalf("missing vs neutral: %+v", d.Scores[0])
	}
}

// Property tests over random elections.
func TestSelectProperties(t *testing.T) {
	gen := rand.New(rand.NewPCG(42, 4242))
	votes := []Vote{Love, Like, Neutral, Dislike, Veto}
	for round := range 3000 {
		nc := 1 + gen.IntN(12)
		k := 1 + gen.IntN(5)
		cands := make([]string, nc)
		for i := range cands {
			cands[i] = fmt.Sprintf("r%02d", i)
		}
		var ballots []Ballot
		for v := range gen.IntN(5) {
			b := Ballot{Voter: fmt.Sprintf("v%d", v), Votes: map[string]Vote{}}
			for _, c := range cands {
				if gen.IntN(5) > 0 { // some votes missing
					b.Votes[c] = votes[gen.IntN(len(votes))]
				}
			}
			ballots = append(ballots, b)
		}
		rules := Rules{TieBreak: []TieBreak{Lottery, Runoff}[gen.IntN(2)], RunoffMinVoters: 3}
		seed := gen.Uint64()
		d := Select(cands, ballots, k, rules, newSeeded(seed))

		vetoed := map[string]bool{}
		for _, b := range ballots {
			for c, v := range b.Votes {
				if v == Veto {
					vetoed[c] = true
				}
			}
		}
		check := func(winners []string) {
			for _, w := range winners {
				if vetoed[w] {
					t.Fatalf("round %d: vetoed %s won", round, w)
				}
			}
			seen := map[string]bool{}
			for _, w := range winners {
				if seen[w] {
					t.Fatalf("round %d: %s won twice", round, w)
				}
				seen[w] = true
			}
		}
		if d.Final() {
			check(d.Winners)
			if len(d.Winners) != k && !d.Incomplete {
				t.Fatalf("round %d: %d winners for k=%d without incomplete: %+v", round, len(d.Winners), k, d)
			}
		} else {
			if len(d.Winners) != 0 || len(d.Runoff.Fixed)+d.Runoff.Pick != k || len(d.Runoff.Candidates) <= d.Runoff.Pick {
				t.Fatalf("round %d: bad runoff %+v", round, d.Runoff)
			}
			check(append(slices.Clone(d.Runoff.Fixed), d.Runoff.Candidates...))
			res := ResolveRunoff(*d.Runoff, nil, d.Scores, newSeeded(seed))
			check(res.Winners)
			if len(res.Winners) != k {
				t.Fatalf("round %d: runoff gave %d winners for k=%d", round, len(res.Winners), k)
			}
		}
		// Same input and seed, same decision.
		again := Select(cands, ballots, k, rules, newSeeded(seed))
		if !slices.Equal(again.Winners, d.Winners) || again.Stage != d.Stage || !slices.Equal(again.Drawn, d.Drawn) {
			t.Fatalf("round %d: not deterministic: %+v vs %+v", round, d, again)
		}
	}
}

// The lottery is uniform: χ² over 3 tied candidates for 1 slot.
func TestLotteryIsUniform(t *testing.T) {
	cands := []string{"a", "b", "c"}
	votes := map[string]Vote{"a": Like, "b": Like, "c": Like}
	ballots := []Ballot{ballot("anna", votes), ballot("ben", votes)}
	const n = 30000
	counts := map[string]int{}
	rng := newSeeded(99)
	for range n {
		d := Select(cands, ballots, 1, lottery, rng)
		counts[d.Winners[0]]++
	}
	expected := float64(n) / 3
	chi2 := 0.0
	for _, c := range cands {
		diff := float64(counts[c]) - expected
		chi2 += diff * diff / expected
	}
	// Critical value for 2 degrees of freedom at p = 0.001.
	if chi2 > 13.82 {
		t.Fatalf("lottery not uniform: χ² = %.2f, counts %v", chi2, counts)
	}
	// And the real source works.
	if v := (CryptoRandom{}).IntN(3); v < 0 || v > 2 {
		t.Fatal(v)
	}
}

func TestVotes(t *testing.T) {
	if Love.Points() != 2 || Like.Points() != 1 || Neutral.Points() != 0 || Dislike.Points() != -1 || Veto.Points() != 0 {
		t.Fatal("scale")
	}
	if Vote("meh").Valid() || !Veto.Valid() {
		t.Fatal("valid")
	}
}
