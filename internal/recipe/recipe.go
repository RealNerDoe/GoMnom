// SPDX-License-Identifier: MPL-2.0

// Package recipe defines the content of a recipe version, validates it,
// scales it and derives allergens and diet suitability from the
// ingredient catalog. A recipe version is immutable once stored; editing
// a recipe stores a new version.
package recipe

import (
	"fmt"
	"math/big"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
)

// Limits.
const (
	MaxTitle        = 120
	MaxDescription  = 2000
	MaxServings     = 50
	MaxMinutes      = 2880 // two days, e.g. for overnight dough
	MaxTags         = 20
	MaxTagLen       = 40
	MaxIngredients  = 100
	MaxSteps        = 60
	MaxStepText     = 2000
	MaxLineName     = 120
	MaxNote         = 200
	MaxGroup        = 60
	MaxShelfLife    = 5 // days in the fridge; the household caps it further
	MaxSourceName   = 120
	MaxSourceURL    = 2000
	MaxStepDuration = 12 * 3600
)

// Content is one version of a recipe as stored and as sent over the API.
type Content struct {
	Title         string   `json:"title"`
	Description   string   `json:"description,omitempty"`
	Language      string   `json:"language"` // de or en
	Servings      int      `json:"servings"`
	ActiveMinutes int      `json:"activeMinutes"`
	TotalMinutes  int      `json:"totalMinutes"`
	Tags          []string `json:"tags"`
	Devices       []string `json:"devices"`
	BatchSuitable bool     `json:"batchSuitable"` // can be cooked for several days
	ShelfLifeDays int      `json:"shelfLifeDays"` // days it keeps in the fridge
	Ingredients   []Line   `json:"ingredients"`
	Steps         []Step   `json:"steps"`
	Source        *Source  `json:"source,omitempty"`
}

// Line is one ingredient line. IngredientID is empty for unmapped lines:
// they are kept as written and show up for review instead of being
// rejected.
type Line struct {
	IngredientID string        `json:"ingredientId,omitempty"`
	Name         string        `json:"name"`
	Amount       string        `json:"amount,omitempty"` // exact, e.g. "3/2"; empty for to_taste
	Unit         quantity.Unit `json:"unit"`
	Note         string        `json:"note,omitempty"`
	Optional     bool          `json:"optional,omitempty"`
	Group        string        `json:"group,omitempty"` // e.g. "Dressing"
}

// Step is one preparation step with optional appliance settings.
type Step struct {
	Text   string   `json:"text"`
	Device *Setting `json:"device,omitempty"`
}

// Setting describes how an appliance is used in a step.
type Setting struct {
	Kind         string `json:"kind"`
	Model        string `json:"model,omitempty"`        // thermomix: tm5, tm6, tm7
	TemperatureC *int   `json:"temperatureC,omitempty"` // °C
	Speed        string `json:"speed,omitempty"`        // thermomix: spoon, 0.5 … 10, turbo
	Reverse      bool   `json:"reverse,omitempty"`      // thermomix: counter-clockwise
	Mode         string `json:"mode,omitempty"`         // see modes
	Watts        *int   `json:"watts,omitempty"`        // microwave
	Seconds      int    `json:"seconds,omitempty"`      // duration
}

// Source records where a recipe came from.
type Source struct {
	Name    string `json:"name,omitempty"`
	URL     string `json:"url,omitempty"`
	License string `json:"license,omitempty"`
}

// Lookup resolves an ingredient ID (built-in or the household's own).
type Lookup func(id string) (catalog.Ingredient, bool)

// Error collects field errors as JSON pointers.
type errs household.ValidationError

func (e *errs) add(field, format string, args ...any) {
	*e = append(*e, household.FieldError{Field: field, Message: fmt.Sprintf(format, args...)})
}

func singleLine(s string) bool { return !strings.ContainsAny(s, "\n\r\t") }

func checkText(e *errs, field, s string, minLen, maxLen int, oneLine bool) {
	n := utf8.RuneCountInString(s)
	switch {
	case n < minLen && minLen == 1:
		e.add(field, "must not be empty")
	case n > maxLen:
		e.add(field, "must be at most %d characters", maxLen)
	case oneLine && !singleLine(s):
		e.add(field, "must be a single line")
	}
}

// Validate normalizes c in place and checks it against the catalog. It
// returns household.ValidationError with JSON pointers on failure.
func Validate(c *Content, lookup Lookup) error {
	var e errs
	c.Title = strings.TrimSpace(c.Title)
	checkText(&e, "/title", c.Title, 1, MaxTitle, true)
	c.Description = strings.TrimSpace(c.Description)
	checkText(&e, "/description", c.Description, 0, MaxDescription, false)
	if c.Language == "" {
		c.Language = "de"
	}
	if c.Language != "de" && c.Language != "en" {
		e.add("/language", "must be de or en")
	}
	if c.Servings < 1 || c.Servings > MaxServings {
		e.add("/servings", "must be between 1 and %d", MaxServings)
	}
	if c.ActiveMinutes < 0 || c.ActiveMinutes > MaxMinutes {
		e.add("/activeMinutes", "must be between 0 and %d", MaxMinutes)
	}
	if c.TotalMinutes < c.ActiveMinutes || c.TotalMinutes > MaxMinutes {
		e.add("/totalMinutes", "must be at least the active time and at most %d", MaxMinutes)
	}
	if c.ShelfLifeDays < 0 || c.ShelfLifeDays > MaxShelfLife {
		e.add("/shelfLifeDays", "must be between 0 and %d", MaxShelfLife)
	}
	c.Tags = normalizeTags(c.Tags)
	if len(c.Tags) > MaxTags {
		e.add("/tags", "at most %d tags", MaxTags)
	}
	for _, t := range c.Tags {
		if utf8.RuneCountInString(t) > MaxTagLen || !singleLine(t) {
			e.add("/tags", "each tag must be a single line of at most %d characters", MaxTagLen)
			break
		}
	}

	if len(c.Ingredients) == 0 || len(c.Ingredients) > MaxIngredients {
		e.add("/ingredients", "must list 1 to %d ingredients", MaxIngredients)
	}
	for n := range c.Ingredients {
		validateLine(&e, fmt.Sprintf("/ingredients/%d", n), &c.Ingredients[n], lookup)
	}

	if len(c.Steps) == 0 || len(c.Steps) > MaxSteps {
		e.add("/steps", "must have 1 to %d steps", MaxSteps)
	}
	devices := slices.Clone(c.Devices)
	for n := range c.Steps {
		s := &c.Steps[n]
		field := fmt.Sprintf("/steps/%d", n)
		s.Text = strings.TrimSpace(s.Text)
		checkText(&e, field+"/text", s.Text, 1, MaxStepText, false)
		if s.Device != nil {
			validateSetting(&e, field+"/device", s.Device)
			devices = append(devices, s.Device.Kind) // a step's appliance is required
		}
	}
	c.Devices = normalizeTags(devices)
	for _, d := range c.Devices {
		if !slices.Contains(household.Devices, d) {
			e.add("/devices", "unknown device %q", d)
		}
	}

	if c.Source != nil {
		c.Source.Name, c.Source.URL, c.Source.License = strings.TrimSpace(c.Source.Name), strings.TrimSpace(c.Source.URL), strings.TrimSpace(c.Source.License)
		checkText(&e, "/source/name", c.Source.Name, 0, MaxSourceName, true)
		checkText(&e, "/source/license", c.Source.License, 0, MaxSourceName, true)
		httpURL := strings.HasPrefix(c.Source.URL, "https://") || strings.HasPrefix(c.Source.URL, "http://")
		if c.Source.URL != "" && (len(c.Source.URL) > MaxSourceURL || !httpURL || !singleLine(c.Source.URL)) {
			e.add("/source/url", "must be an http(s) URL of at most %d characters", MaxSourceURL)
		}
		if *c.Source == (Source{}) {
			c.Source = nil
		}
	}
	if len(e) > 0 {
		return household.ValidationError(e)
	}
	return nil
}

func validateLine(e *errs, field string, l *Line, lookup Lookup) {
	l.Name, l.Note, l.Group = strings.TrimSpace(l.Name), strings.TrimSpace(l.Note), strings.TrimSpace(l.Group)
	l.IngredientID = strings.TrimSpace(l.IngredientID)
	if l.IngredientID != "" {
		ing, ok := lookup(l.IngredientID)
		switch {
		case !ok:
			e.add(field+"/ingredientId", "unknown ingredient; leave it empty to keep the line unmapped")
		case l.Name == "":
			l.Name = ing.Name.For("de")
		}
	}
	checkText(e, field+"/name", l.Name, 1, MaxLineName, true)
	checkText(e, field+"/note", l.Note, 0, MaxNote, true)
	checkText(e, field+"/group", l.Group, 0, MaxGroup, true)
	if !l.Unit.Valid() {
		e.add(field+"/unit", "unknown unit")
		return
	}
	switch {
	case !l.Unit.NeedsAmount():
		l.Amount = ""
	case l.Unit == quantity.Pinch && strings.TrimSpace(l.Amount) == "":
		l.Amount = "1"
	}
	if l.Unit.NeedsAmount() {
		q, err := quantity.New(l.Amount, l.Unit)
		if err != nil {
			e.add(field+"/amount", "must be a positive number such as 2, 1.5 or 1/3")
			return
		}
		l.Amount = quantity.MarshalAmount(q.Amount)
	}
}

// Appliance setting limits.
var (
	thermomixModels = []string{"tm5", "tm6", "tm7"}
	thermomixSpeeds = func() []string {
		out := []string{"spoon", "0.5"}
		for i := 1; i <= 10; i++ {
			out = append(out, fmt.Sprint(i))
			if i < 10 {
				out = append(out, fmt.Sprintf("%d.5", i))
			}
		}
		return append(out, "turbo")
	}()
	modes = map[string][]string{
		"oven":            {"top_bottom", "convection", "grill", "steam"},
		"stove":           {"low", "medium", "high"},
		"pressure_cooker": {"low", "high"},
		"thermomix":       {"knead", "steam", "high_temperature", "sous_vide", "fermentation"},
	}
	// Temperature ranges in °C; a missing kind takes no temperature.
	temperatures = map[string][2]int{
		"thermomix": {37, 160},
		"oven":      {30, 300},
		"air_fryer": {40, 230},
		"grill":     {80, 350},
	}
	maxSeconds = map[string]int{"microwave": 3600, "air_fryer": 3 * 3600, "pressure_cooker": 4 * 3600, "blender": 600}
)

// speedValue returns the numeric thermomix speed (turbo = 11, spoon = 0).
func speedValue(s string) float64 {
	switch s {
	case "spoon":
		return 0
	case "turbo":
		return 11
	}
	var v float64
	_, _ = fmt.Sscan(s, &v)
	return v
}

func validateSetting(e *errs, field string, s *Setting) {
	s.Kind, s.Model, s.Speed, s.Mode = strings.TrimSpace(s.Kind), strings.ToLower(strings.TrimSpace(s.Model)), strings.TrimSpace(s.Speed), strings.TrimSpace(s.Mode)
	if !slices.Contains(household.Devices, s.Kind) {
		e.add(field+"/kind", "unknown appliance")
		return
	}
	if s.Seconds < 0 || s.Seconds > min(MaxStepDuration, valueOr(maxSeconds[s.Kind], MaxStepDuration)) {
		e.add(field+"/seconds", "must be between 0 and %d", min(MaxStepDuration, valueOr(maxSeconds[s.Kind], MaxStepDuration)))
	}
	if s.TemperatureC != nil {
		r, ok := temperatures[s.Kind]
		switch {
		case !ok:
			e.add(field+"/temperatureC", "%s takes no temperature", s.Kind)
		case *s.TemperatureC < r[0] || *s.TemperatureC > r[1]:
			e.add(field+"/temperatureC", "must be between %d and %d °C", r[0], r[1])
		}
	}
	if s.Mode != "" && !slices.Contains(modes[s.Kind], s.Mode) {
		e.add(field+"/mode", "unknown mode for %s", s.Kind)
	}
	if s.Watts != nil && (s.Kind != "microwave" || *s.Watts < 80 || *s.Watts > 1200) {
		e.add(field+"/watts", "only for the microwave, 80 to 1200 W")
	}
	if s.Kind != "thermomix" {
		if s.Model != "" || s.Speed != "" || s.Reverse {
			e.add(field, "model, speed and reverse are Thermomix settings")
		}
		return
	}
	if s.Model != "" && !slices.Contains(thermomixModels, s.Model) {
		e.add(field+"/model", "must be tm5, tm6 or tm7")
	}
	if s.Speed != "" && !slices.Contains(thermomixSpeeds, s.Speed) {
		e.add(field+"/speed", "must be spoon, 0.5 to 10 in steps of 0.5, or turbo")
		return
	}
	temp := 0
	if s.TemperatureC != nil {
		temp = *s.TemperatureC
	}
	// Safety: hot contents must not be spun fast, turbo only cold and in
	// short pulses, and temperatures above 120 °C need a TM6 or newer.
	speed := speedValue(s.Speed)
	switch {
	case temp > 60 && speed > 6:
		e.add(field+"/speed", "above 60 °C the speed must be 6 or lower (hot contents can splash out)")
	case s.Speed == "turbo" && temp > 0:
		e.add(field+"/speed", "turbo is only allowed without heating")
	case s.Speed == "turbo" && (s.Seconds < 1 || s.Seconds > 10):
		e.add(field+"/seconds", "turbo runs in pulses of 1 to 10 seconds")
	}
	if temp > 120 && (s.Model == "" || s.Model == "tm5") {
		e.add(field+"/temperatureC", "above 120 °C needs model tm6 or tm7")
	}
	if s.Mode == "knead" && (temp > 37 || (s.Speed != "" && s.Speed != "spoon")) {
		e.add(field+"/mode", "kneading runs without heat and without a speed setting")
	}
}

func valueOr(v, fallback int) int {
	if v == 0 {
		return fallback
	}
	return v
}

func normalizeTags(in []string) []string {
	out := make([]string, 0, len(in))
	for _, t := range in {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			out = append(out, t)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Scale returns a copy for another number of servings. Amounts stay exact.
func (c Content) Scale(servings int) (Content, error) {
	if servings < 1 || servings > MaxServings*4 {
		return c, fmt.Errorf("servings must be between 1 and %d", MaxServings*4)
	}
	out := c
	out.Servings = servings
	out.Ingredients = slices.Clone(c.Ingredients)
	factor := big.NewRat(int64(servings), int64(c.Servings))
	for n, l := range out.Ingredients {
		if l.Amount == "" {
			continue
		}
		a, err := quantity.UnmarshalAmount(l.Amount)
		if err != nil {
			return c, err
		}
		out.Ingredients[n].Amount = quantity.MarshalAmount(a.Mul(a, factor))
	}
	return out, nil
}

// Suitability of a recipe for a diet.
const (
	Yes     = "yes"
	No      = "no"
	Unknown = "unknown" // unmapped ingredients prevent a guarantee
)

// Issue is a hint about a line that needs attention.
type Issue struct {
	Field string // JSON pointer, e.g. /ingredients/3
	Code  string // unmapped, unit_not_convertible, retired
}

// Derived is computed from the content and the catalog at read time, so
// catalog corrections apply to all recipes.
type Derived struct {
	Allergens []string
	Diets     map[string]string // diet tag → yes/no/unknown
	Issues    []Issue
}

// Derive computes allergens, diet suitability and issues. Optional lines
// count: a hard rule must hold whatever the cook decides.
func Derive(c Content, lookup Lookup) Derived {
	d := Derived{Allergens: []string{}, Diets: map[string]string{}, Issues: []Issue{}}
	excluded := map[string]bool{}
	unmapped := false
	for n, l := range c.Ingredients {
		field := fmt.Sprintf("/ingredients/%d", n)
		ing, ok := catalog.Ingredient{}, false
		if l.IngredientID != "" {
			ing, ok = lookup(l.IngredientID)
		}
		if !ok {
			unmapped = true
			d.Issues = append(d.Issues, Issue{Field: field, Code: "unmapped"})
			continue
		}
		if ing.Retired {
			d.Issues = append(d.Issues, Issue{Field: field, Code: "retired"})
		}
		d.Allergens = append(d.Allergens, ing.Allergens...)
		for _, x := range ing.ExcludesDiets {
			excluded[x] = true
		}
		if l.Unit.NeedsAmount() && l.Unit != quantity.Pinch && !ing.Accepts(l.Unit) {
			d.Issues = append(d.Issues, Issue{Field: field, Code: "unit_not_convertible"})
		}
	}
	slices.Sort(d.Allergens)
	d.Allergens = slices.Compact(d.Allergens)
	for _, diet := range household.DietTags {
		switch {
		case excluded[diet]:
			d.Diets[diet] = No
		case unmapped:
			d.Diets[diet] = Unknown
		default:
			d.Diets[diet] = Yes
		}
	}
	return d
}

// SearchText is the text indexed for full-text search.
func SearchText(c Content, lookup Lookup) string {
	parts := slices.Clone(c.Tags)
	for _, l := range c.Ingredients {
		parts = append(parts, l.Name)
		if ing, ok := lookup(l.IngredientID); ok && l.IngredientID != "" {
			parts = append(parts, ing.Name.De, ing.Name.En)
			parts = append(parts, ing.Synonyms...)
		}
	}
	return strings.Join(parts, " ")
}

// IngredientIDs lists the distinct mapped ingredients.
func IngredientIDs(c Content) []string {
	var ids []string
	for _, l := range c.Ingredients {
		if l.IngredientID != "" {
			ids = append(ids, l.IngredientID)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}
