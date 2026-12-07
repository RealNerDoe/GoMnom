// SPDX-License-Identifier: MPL-2.0

package catalog

import (
	"slices"
	"strings"
	"unicode"

	"github.com/RealNerDoe/GoMnom/internal/quantity"
)

// Match scores.
const (
	ScoreExact   = 100 // name or synonym, as written
	ScoreStemmed = 90  // same words up to plural endings
	scoreWords   = 60  // all words of a name occur in the text
	scorePrefix  = 40  // text is the start of a name (typing)
	bonusUnit    = 5   // the unit fits the ingredient
	bonusCustom  = 1   // household ingredients win ties
)

// MaxCandidates is the number of candidates returned per text.
const MaxCandidates = 5

// Candidate is a scored match.
type Candidate struct {
	Ingredient Ingredient
	Score      int
}

// Result is the outcome for one text. Confident means the best candidate
// can be used without asking: an exact or stemmed hit that is clearly
// ahead of the runner-up.
type Result struct {
	Candidates []Candidate
	Confident  bool
}

// Matcher matches free text against a fixed set of ingredients.
type Matcher struct {
	entries []entry
}

type entry struct {
	ing  Ingredient
	keys []key
}

type key struct {
	exact string   // normalized
	stems []string // stemmed words
}

// NewMatcher indexes ingredients (built-ins and one household's custom
// ones). Retired built-ins are skipped.
func NewMatcher(ings []Ingredient) *Matcher {
	m := &Matcher{entries: make([]entry, 0, len(ings))}
	for _, ing := range ings {
		if ing.Retired {
			continue
		}
		e := entry{ing: ing}
		for _, name := range append([]string{ing.Name.De, ing.Name.En}, ing.Synonyms...) {
			if n := Normalize(name); n != "" {
				e.keys = append(e.keys, key{exact: n, stems: stems(n)})
			}
		}
		m.entries = append(m.entries, e)
	}
	return m
}

// Match finds catalog candidates for an ingredient text such as
// "rote Zwiebeln" or "1 tsp paprika" (amounts must already be removed).
// unit may be empty; when set it breaks ties between ingredients of
// different dimensions ("Paprika" in pieces is a bell pepper, in
// teaspoons the spice).
func (m *Matcher) Match(text string, unit quantity.Unit) Result {
	n := Normalize(text)
	if n == "" {
		return Result{}
	}
	textStems := stems(n)
	var out []Candidate
	for _, e := range m.entries {
		best := 0
		for _, k := range e.keys {
			best = max(best, score(n, textStems, k))
		}
		if best == 0 {
			continue
		}
		if unit != "" && e.ing.Accepts(unit) {
			best += bonusUnit
		}
		if !e.ing.Builtin() {
			best += bonusCustom
		}
		out = append(out, Candidate{Ingredient: e.ing, Score: best})
	}
	slices.SortStableFunc(out, func(a, b Candidate) int {
		if a.Score != b.Score {
			return b.Score - a.Score
		}
		return strings.Compare(a.Ingredient.Name.For("de"), b.Ingredient.Name.For("de"))
	})
	if len(out) > MaxCandidates {
		out = out[:MaxCandidates]
	}
	res := Result{Candidates: out}
	if len(out) > 0 && out[0].Score >= ScoreStemmed && (len(out) == 1 || out[0].Score-out[1].Score >= bonusUnit) {
		res.Confident = true
	}
	return res
}

func score(text string, textStems []string, k key) int {
	switch {
	case text == k.exact:
		return ScoreExact
	case slices.Equal(textStems, k.stems):
		return ScoreStemmed
	case containsAll(textStems, k.stems):
		// Longer names are more specific: "rote zwiebel" beats "zwiebel".
		return scoreWords + 5*min(len(k.stems), 4)
	case len(text) >= 3 && strings.HasPrefix(k.exact, text):
		return scorePrefix
	}
	return 0
}

func containsAll(have, need []string) bool {
	for _, w := range need {
		if !slices.Contains(have, w) {
			return false
		}
	}
	return len(need) > 0
}

// Normalize lowercases, drops parenthesized remarks and punctuation and
// collapses spaces: "Zwiebeln (rot, gewürfelt)" → "zwiebeln".
func Normalize(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	depth := 0
	space := false
	for _, c := range s {
		switch {
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth = max(depth-1, 0)
		case depth > 0:
		case unicode.IsLetter(c) || unicode.IsDigit(c):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(c)
		default: // spaces, hyphens, commas, …
			space = true
		}
	}
	return b.String()
}

func stems(normalized string) []string {
	words := strings.Fields(normalized)
	for i, w := range words {
		words[i] = stem(w)
	}
	return words
}

// stem removes common German and English plural endings. It is applied to
// both sides, so it only has to be consistent, not linguistically right.
func stem(w string) string {
	if len([]rune(w)) <= 3 {
		return w
	}
	for _, suffix := range []string{"en", "es", "n", "e", "s"} {
		if strings.HasSuffix(w, suffix) {
			return strings.TrimSuffix(w, suffix)
		}
	}
	return w
}
