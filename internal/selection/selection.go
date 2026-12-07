// SPDX-License-Identifier: MPL-2.0

// Package selection picks the winners of a vote. Select is a pure
// function: the same candidates, ballots, rules and random source always
// give the same decision, so a decision can be stored, explained and
// replayed.
//
// Scale (E4): love 2, like 1, neutral 0, dislike −1; a veto removes the
// candidate. A missing vote counts 0 points (E6) but is reported apart from
// "neutral". Candidates with a negative sum or any dislike are only chosen
// as marked fillers (E7). Ties are broken by the lowest single vote
// (maximin), then fewer dislikes, then more loves, never by ID; a tie that
// remains at the boundary is decided by lottery, or by a runoff when the
// rules ask for it and enough people voted (E2, E3).
package selection

import (
	"crypto/rand"
	"math/big"
	"slices"
	"strings"
)

// Vote is one person's verdict on one candidate.
type Vote string

// Votes.
const (
	Love    Vote = "love"
	Like    Vote = "like"
	Neutral Vote = "neutral"
	Dislike Vote = "dislike"
	Veto    Vote = "veto"
)

// Points of a vote; Veto has none (it excludes).
func (v Vote) Points() int {
	switch v {
	case Love:
		return 2
	case Like:
		return 1
	case Dislike:
		return -1
	}
	return 0
}

// Valid reports whether v is a known vote.
func (v Vote) Valid() bool {
	return v == Love || v == Like || v == Neutral || v == Dislike || v == Veto
}

// Ballot holds one voter's votes by candidate ID. Candidates without an
// entry were not voted on.
type Ballot struct {
	Voter string
	Votes map[string]Vote
}

// TieBreak is the method for a tie that remains at the boundary.
type TieBreak string

// Tie-break methods.
const (
	Lottery TieBreak = "lottery"
	Runoff  TieBreak = "runoff"
)

// Rules configure a selection.
type Rules struct {
	TieBreak TieBreak
	// RunoffMinVoters is the number of voters from which a runoff is held
	// instead of a lottery (E2: from 3; below that a runoff between two
	// people rarely changes anything).
	RunoffMinVoters int
}

// DefaultRules: lottery for small households, runoff from three voters.
var DefaultRules = Rules{TieBreak: Runoff, RunoffMinVoters: 3}

// RandomSource draws uniformly from [0, n).
type RandomSource interface {
	IntN(n int) int
}

// CryptoRandom draws from crypto/rand; use it for real decisions.
type CryptoRandom struct{}

// IntN implements RandomSource.
func (CryptoRandom) IntN(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic(err) // the system's random source failed; nothing sensible remains
	}
	return int(v.Int64())
}

// Stage names what decided the boundary.
type Stage string

// Stages, from "no tie" to the last resort.
const (
	StageNone     Stage = "none"     // the k-th and (k+1)-th differ in sum
	StageMaximin  Stage = "maximin"  // decided by the lowest single vote
	StageDislikes Stage = "dislikes" // decided by fewer dislikes
	StageLoves    Stage = "loves"    // decided by more loves
	StageLottery  Stage = "lottery"
	StageRunoff   Stage = "runoff"
	StageFallback Stage = "fallback" // nobody voted: lottery among all
	StageOverride Stage = "override" // set by an owner or admin
)

// Score is the tally of one candidate.
type Score struct {
	ID       string `json:"id"`
	Sum      int    `json:"sum"`
	Min      int    `json:"min"` // lowest single vote; missing votes count 0
	Dislikes int    `json:"dislikes"`
	Loves    int    `json:"loves"`
	Votes    int    `json:"votes"`   // votes cast (including neutral)
	Missing  int    `json:"missing"` // voters who did not vote on it
	Vetoed   bool   `json:"vetoed"`
	Filler   bool   // negative sum or a dislike: only chosen to fill up
}

// RunoffRequest describes a pending runoff: Pick of Candidates are to be
// chosen; Fixed already won.
type RunoffRequest struct {
	Candidates []string `json:"candidates"`
	Fixed      []string `json:"fixed"`
	Pick       int
}

// Decision is the outcome of Select.
type Decision struct {
	Winners    []string       `json:"winners"`    // in rank order; empty while a runoff is pending
	Fillers    []string       `json:"fillers"`    // winners chosen only to fill up (subset of Winners)
	Incomplete bool           `json:"incomplete"` // fewer eligible candidates than slots
	Stage      Stage          `json:"stage"`
	Tied       []string       `json:"tied"`  // the boundary tie, if any
	Drawn      []string       `json:"drawn"` // lottery result among Tied
	Runoff     *RunoffRequest `json:"runoff,omitempty"`
	Scores     []Score        `json:"scores"` // all candidates, ranked; vetoed ones last
}

// Final reports whether the decision needs no runoff.
func (d Decision) Final() bool { return d.Runoff == nil }

func tally(candidates []string, ballots []Ballot) []Score {
	scores := make([]Score, len(candidates))
	for i, id := range candidates {
		s := Score{ID: id, Min: 2}
		for _, b := range ballots {
			v, ok := b.Votes[id]
			if !ok {
				s.Missing++
				s.Min = min(s.Min, 0)
				continue
			}
			s.Votes++
			switch v {
			case Veto:
				s.Vetoed = true
			case Love:
				s.Loves++
			case Dislike:
				s.Dislikes++
			}
			s.Sum += v.Points()
			s.Min = min(s.Min, v.Points())
		}
		if len(ballots) == 0 {
			s.Min = 0
		}
		s.Filler = s.Sum < 0 || s.Dislikes > 0
		scores[i] = s
	}
	return scores
}

// compare orders candidates: vetoed last, fillers after regular ones, then
// by sum, maximin, dislikes and loves. Equal keys compare as 0; IDs never
// decide.
func compare(a, b Score) int {
	switch {
	case a.Vetoed != b.Vetoed:
		return boolCmp(a.Vetoed, b.Vetoed)
	case a.Filler != b.Filler:
		return boolCmp(a.Filler, b.Filler)
	case a.Sum != b.Sum:
		return b.Sum - a.Sum
	case a.Min != b.Min:
		return b.Min - a.Min
	case a.Dislikes != b.Dislikes:
		return a.Dislikes - b.Dislikes
	}
	return b.Loves - a.Loves
}

func boolCmp(a, b bool) int {
	if a == b {
		return 0
	}
	if a {
		return 1
	}
	return -1
}

// stageBetween names the first criterion that separates a (rank k) from b
// (rank k+1).
func stageBetween(a, b Score) Stage {
	switch {
	case a.Vetoed != b.Vetoed, a.Filler != b.Filler, a.Sum != b.Sum:
		return StageNone
	case a.Min != b.Min:
		return StageMaximin
	case a.Dislikes != b.Dislikes:
		return StageDislikes
	}
	return StageLoves
}

// draw picks n of ids uniformly (partial Fisher-Yates over a sorted copy,
// so the result depends only on the set and the random source).
func draw(ids []string, n int, rng RandomSource) []string {
	pool := slices.Clone(ids)
	slices.Sort(pool)
	for i := 0; i < n; i++ {
		j := i + rng.IntN(len(pool)-i)
		pool[i], pool[j] = pool[j], pool[i]
	}
	return pool[:n]
}

// Select chooses k winners among candidates.
func Select(candidates []string, ballots []Ballot, k int, rules Rules, rng RandomSource) Decision {
	scores := tally(candidates, ballots)
	slices.SortStableFunc(scores, func(a, b Score) int {
		if c := compare(a, b); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID) // stable output only; ties are resolved below
	})
	d := Decision{Scores: scores, Stage: StageNone}
	var eligible []Score
	for _, s := range scores {
		if !s.Vetoed {
			eligible = append(eligible, s)
		}
	}
	if k <= 0 {
		return d
	}
	if len(eligible) <= k {
		for _, s := range eligible {
			d.Winners = append(d.Winners, s.ID)
		}
		d.Incomplete = len(eligible) < k
		d.Fillers = fillers(d.Winners, scores)
		return d
	}

	if votesCast(ballots) == 0 {
		// Nobody voted (E6): draw among all eligible, marked as fallback.
		ids := make([]string, len(eligible))
		for i, s := range eligible {
			ids[i] = s.ID
		}
		d.Stage, d.Tied = StageFallback, ids
		d.Drawn = draw(ids, k, rng)
		d.Winners = d.Drawn
		return d
	}

	boundary, next := eligible[k-1], eligible[k]
	if compare(boundary, next) != 0 {
		d.Stage = stageBetween(boundary, next)
		for _, s := range eligible[:k] {
			d.Winners = append(d.Winners, s.ID)
		}
		d.Fillers = fillers(d.Winners, scores)
		return d
	}

	// A tie at the boundary: everyone equal to the k-th competes for the
	// slots left after the clearly better ones.
	var fixed, tied []string
	for _, s := range eligible {
		switch c := compare(s, boundary); {
		case c < 0:
			fixed = append(fixed, s.ID)
		case c == 0:
			tied = append(tied, s.ID)
		}
	}
	need := k - len(fixed)
	d.Tied = tied
	if rules.TieBreak == Runoff && len(ballots) >= max(rules.RunoffMinVoters, 1) {
		d.Stage = StageRunoff
		d.Runoff = &RunoffRequest{Candidates: tied, Fixed: fixed, Pick: need}
		return d
	}
	d.Stage = StageLottery
	d.Drawn = draw(tied, need, rng)
	d.Winners = append(fixed, d.Drawn...)
	d.Fillers = fillers(d.Winners, scores)
	return d
}

func votesCast(ballots []Ballot) int {
	n := 0
	for _, b := range ballots {
		n += len(b.Votes)
	}
	return n
}

func fillers(winners []string, scores []Score) []string {
	var out []string
	for _, s := range scores {
		if s.Filler && slices.Contains(winners, s.ID) {
			out = append(out, s.ID)
		}
	}
	return out
}

// RunoffBallot is one voter's picks in a runoff ("choose m of n", E3).
type RunoffBallot struct {
	Voter string
	Picks []string
}

// ResolveRunoff decides a runoff: the most picked win; a remaining tie is
// drawn by lottery. Picks outside the runoff and duplicate picks are
// ignored; each voter counts at most Pick picks.
func ResolveRunoff(r RunoffRequest, ballots []RunoffBallot, scores []Score, rng RandomSource) Decision {
	count := map[string]int{}
	for _, b := range ballots {
		seen := map[string]bool{}
		for _, p := range b.Picks {
			if len(seen) == r.Pick {
				break
			}
			if slices.Contains(r.Candidates, p) && !seen[p] {
				seen[p] = true
				count[p]++
			}
		}
	}
	ranked := slices.Clone(r.Candidates)
	slices.SortStableFunc(ranked, func(a, b string) int {
		if count[a] != count[b] {
			return count[b] - count[a]
		}
		return strings.Compare(a, b)
	})
	d := Decision{Stage: StageRunoff, Tied: r.Candidates, Scores: scores}
	winners := slices.Clone(r.Fixed)
	boundary := count[ranked[r.Pick-1]]
	var sure, tied []string
	for _, id := range ranked {
		switch {
		case count[id] > boundary:
			sure = append(sure, id)
		case count[id] == boundary:
			tied = append(tied, id)
		}
	}
	winners = append(winners, sure...)
	if need := r.Pick - len(sure); need > 0 {
		if len(tied) > need {
			d.Stage = StageLottery
			d.Drawn = draw(tied, need, rng)
			winners = append(winners, d.Drawn...)
		} else {
			winners = append(winners, tied...)
		}
	}
	d.Winners = winners
	d.Fillers = fillers(winners, scores)
	return d
}
