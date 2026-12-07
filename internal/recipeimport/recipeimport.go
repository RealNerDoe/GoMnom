// SPDX-License-Identifier: MPL-2.0

// Package recipeimport turns a web page with schema.org Recipe data
// (JSON-LD) into a recipe draft. It never fails on odd data: what cannot
// be understood is kept as text and reported as a warning.
package recipeimport

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/RealNerDoe/GoMnom/internal/quantity"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
)

// ErrNoRecipe means the page has no schema.org Recipe.
var ErrNoRecipe = errors.New("no schema.org recipe found on the page")

// DefaultServings is used when the page does not state a yield.
const DefaultServings = 4

var (
	ldJSON = regexp.MustCompile(`(?is)<script[^>]*type\s*=\s*["']?application/ld\+json["']?[^>]*>(.*?)</script\s*>`)
	tags   = regexp.MustCompile(`(?s)<[^>]*>`)
	spaces = regexp.MustCompile(`\s+`)
	// Some sites put all steps in one string, separated by line breaks.
	lineBreaks = regexp.MustCompile(`(?i)<br\s*/?>|</p>|\n`)
)

// Draft is the result of parsing a page.
type Draft struct {
	Content  recipe.Content
	Warnings []string
}

// Parse extracts the first schema.org Recipe from the page's JSON-LD.
func Parse(page []byte, pageURL, siteName string) (Draft, error) {
	for _, m := range ldJSON.FindAllSubmatch(page, 20) {
		var doc any
		if err := json.Unmarshal(m[1], &doc); err != nil {
			continue
		}
		if r := findRecipe(doc, 0); r != nil {
			return build(r, pageURL, siteName), nil
		}
	}
	return Draft{}, ErrNoRecipe
}

// findRecipe searches objects, arrays and @graph for @type Recipe.
func findRecipe(v any, depth int) map[string]any {
	if depth > 6 {
		return nil
	}
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if r := findRecipe(e, depth+1); r != nil {
				return r
			}
		}
	case map[string]any:
		if isRecipe(x["@type"]) {
			return x
		}
		if g, ok := x["@graph"]; ok {
			return findRecipe(g, depth+1)
		}
		if e, ok := x["mainEntity"]; ok {
			return findRecipe(e, depth+1)
		}
	}
	return nil
}

func isRecipe(t any) bool {
	switch x := t.(type) {
	case string:
		return strings.EqualFold(x, "Recipe") || strings.HasSuffix(strings.ToLower(x), "/recipe")
	case []any:
		for _, e := range x {
			if isRecipe(e) {
				return true
			}
		}
	}
	return false
}

// text returns plain text: HTML removed, entities decoded, spaces collapsed.
func text(v any) string {
	var s string
	switch x := v.(type) {
	case string:
		s = x
	case float64:
		s = strconv.FormatFloat(x, 'f', -1, 64)
	case []any:
		if len(x) > 0 {
			return text(x[0])
		}
	case map[string]any:
		for _, k := range []string{"text", "name", "@value"} {
			if t, ok := x[k]; ok {
				return text(t)
			}
		}
	}
	s = html.UnescapeString(tags.ReplaceAllString(s, " "))
	return strings.TrimSpace(spaces.ReplaceAllString(s, " "))
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

func build(r map[string]any, pageURL, siteName string) Draft {
	var d Draft
	warn := func(format string, args ...any) { d.Warnings = append(d.Warnings, fmt.Sprintf(format, args...)) }
	c := &d.Content
	c.Title = truncate(text(r["name"]), recipe.MaxTitle)
	if c.Title == "" {
		c.Title = "Importiertes Rezept"
		warn("the page has no recipe name")
	}
	c.Description = truncate(text(r["description"]), recipe.MaxDescription)
	c.Language = "de"
	if lang := strings.ToLower(text(r["inLanguage"])); strings.HasPrefix(lang, "en") {
		c.Language = "en"
	}

	c.Servings = servings(r["recipeYield"])
	if c.Servings == 0 {
		c.Servings = DefaultServings
		warn("no servings stated; assumed %d", DefaultServings)
	}

	prep, cook, total := minutes(r["prepTime"]), minutes(r["cookTime"]), minutes(r["totalTime"])
	if total == 0 {
		total = prep + cook
	}
	active := prep
	if active == 0 {
		active = min(total, 30)
	}
	c.TotalMinutes = min(max(total, active), recipe.MaxMinutes)
	c.ActiveMinutes = min(active, c.TotalMinutes)
	if total == 0 {
		warn("no preparation time stated")
	}

	for _, field := range []string{"keywords", "recipeCategory", "recipeCuisine"} {
		for _, t := range list(r[field]) {
			for _, part := range strings.Split(t, ",") {
				if part = strings.TrimSpace(part); part != "" && utf8.RuneCountInString(part) <= recipe.MaxTagLen && len(c.Tags) < recipe.MaxTags {
					c.Tags = append(c.Tags, part)
				}
			}
		}
	}

	for _, raw := range list(r["recipeIngredient"]) {
		if len(c.Ingredients) == recipe.MaxIngredients {
			warn("more than %d ingredients; the rest was left out", recipe.MaxIngredients)
			break
		}
		if l, ok := ParseLine(raw); ok {
			c.Ingredients = append(c.Ingredients, l)
		}
	}
	if len(c.Ingredients) == 0 {
		warn("no ingredients found")
	}

	for _, s := range steps(r["recipeInstructions"], 0) {
		if len(c.Steps) == recipe.MaxSteps {
			warn("more than %d steps; the rest was left out", recipe.MaxSteps)
			break
		}
		c.Steps = append(c.Steps, recipe.Step{Text: truncate(s, recipe.MaxStepText)})
	}
	if len(c.Steps) == 0 {
		warn("no instructions found")
	}

	c.Source = &recipe.Source{Name: truncate(siteName, recipe.MaxSourceName), URL: pageURL}
	if a := text(r["author"]); a != "" && siteName == "" {
		c.Source.Name = truncate(a, recipe.MaxSourceName)
	}
	return d
}

// list returns the plain-text items of a string or an array.
func list(v any) []string {
	switch x := v.(type) {
	case string:
		if t := text(x); t != "" {
			return []string{t}
		}
	case []any:
		var out []string
		for _, e := range x {
			if t := text(e); t != "" {
				out = append(out, t)
			}
		}
		return out
	}
	return nil
}

// steps flattens HowToStep, HowToSection and plain strings.
func steps(v any, depth int) []string {
	if depth > 4 {
		return nil
	}
	switch x := v.(type) {
	case string:
		var out []string
		for _, line := range lineBreaks.Split(x, -1) {
			if t := text(line); t != "" {
				out = append(out, t)
			}
		}
		return out
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, steps(e, depth+1)...)
		}
		return out
	case map[string]any:
		if items, ok := x["itemListElement"]; ok {
			return steps(items, depth+1)
		}
		if t := text(x["text"]); t != "" {
			return []string{t}
		}
		if t := text(x["name"]); t != "" {
			return []string{t}
		}
	}
	return nil
}

var firstInt = regexp.MustCompile(`\d+`)

func servings(v any) int {
	for _, s := range list(v) {
		if m := firstInt.FindString(s); m != "" {
			if n, err := strconv.Atoi(m); err == nil && n >= 1 && n <= recipe.MaxServings {
				return n
			}
		}
	}
	if f, ok := v.(float64); ok && f >= 1 && f <= recipe.MaxServings {
		return int(f)
	}
	return 0
}

var isoDuration = regexp.MustCompile(`^P(?:(\d+(?:\.\d+)?)D)?(?:T(?:(\d+(?:\.\d+)?)H)?(?:(\d+(?:\.\d+)?)M)?(?:(\d+(?:\.\d+)?)S)?)?$`)

// minutes parses ISO 8601 durations such as PT1H30M (0 if unknown).
func minutes(v any) int {
	m := isoDuration.FindStringSubmatch(strings.ToUpper(text(v)))
	if m == nil {
		return 0
	}
	f := func(s string) float64 { x, _ := strconv.ParseFloat(s, 64); return x }
	total := f(m[1])*1440 + f(m[2])*60 + f(m[3]) + f(m[4])/60
	if total <= 0 || total > recipe.MaxMinutes {
		return 0
	}
	return int(math.Round(total))
}

// ParseLine splits "1 ½ EL Olivenöl (extra vergine)" into amount, unit
// and name. Lines without a readable amount become "to taste" with the
// original text as name, so nothing is lost.
func ParseLine(raw string) (recipe.Line, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return recipe.Line{}, false
	}
	words := strings.Fields(splitGlued(raw))
	l := recipe.Line{Unit: quantity.ToTaste}
	// The amount is the longest prefix of up to three words that parses
	// ("1", "1 1/2", "1 ½"); ranges like "2-3" use the upper bound.
	n := 0
	var amount string
	for k := min(3, len(words)); k >= 1; k-- {
		cand := strings.Join(words[:k], " ")
		if lo, hi, ok := strings.Cut(cand, "-"); ok && k == 1 {
			if _, err := quantity.ParseAmount(lo); err == nil {
				cand = hi
			}
		}
		if a, err := quantity.ParseAmount(cand); err == nil && a.Sign() > 0 {
			n, amount = k, quantity.MarshalAmount(a)
			break
		}
	}
	rest := words[n:]
	if n > 0 {
		l.Amount, l.Unit = amount, quantity.Piece
		if len(rest) > 1 {
			if u, err := quantity.ParseUnit(rest[0]); err == nil && u.NeedsAmount() {
				l.Unit, rest = u, rest[1:]
			}
		}
	} else if len(words) > 1 {
		if u, err := quantity.ParseUnit(words[0]); err == nil && u == quantity.Pinch {
			l.Amount, l.Unit, rest = "1", quantity.Pinch, words[1:]
		}
	}
	name := strings.Join(rest, " ")
	// Keep remarks in parentheses or after a comma as a note.
	if i := strings.IndexAny(name, "(,"); i > 0 {
		l.Note = truncate(strings.Trim(strings.TrimSpace(name[i:]), "(),. "), recipe.MaxNote)
		name = strings.TrimSpace(name[:i])
	}
	if name == "" {
		name = raw
	}
	l.Name = truncate(name, recipe.MaxLineName)
	return l, true
}

// splitGlued separates "200g" into "200 g".
func splitGlued(s string) string {
	var b strings.Builder
	prevDigit := false
	for _, r := range s {
		if prevDigit && unicode.IsLetter(r) {
			b.WriteRune(' ')
		}
		prevDigit = unicode.IsDigit(r)
		b.WriteRune(r)
	}
	return b.String()
}
