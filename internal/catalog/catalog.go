// SPDX-License-Identifier: MPL-2.0

// Package catalog describes ingredients: the built-in catalog that ships
// with GoMnom (seed/catalog.json, CC0) and the custom ingredients of a
// household. It validates ingredients, derives conversion facts for the
// quantity package and matches free-text ingredient names to catalog
// entries.
package catalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
	"github.com/RealNerDoe/GoMnom/seed"
)

// Categories are shopping-list sections, in shop walking order.
var Categories = []string{"produce", "bakery", "chilled", "frozen", "dry", "canned", "spices", "other"}

// Limits for ingredient fields.
const (
	maxNameLen    = 80
	maxSynonyms   = 20
	maxSynonymLen = 80
	maxPackages   = 4
	maxPerPiece   = 10_000 // g
	maxDensity    = 25     // g/ml (no food is denser)
)

// Names holds the display name per language. At least one is set; the
// other falls back to it.
type Names struct {
	De string `json:"de,omitempty"`
	En string `json:"en,omitempty"`
}

// For returns the name in lang ("de" or "en"), falling back to the other.
func (n Names) For(lang string) string {
	if lang == "en" && n.En != "" || n.De == "" {
		return n.En
	}
	return n.De
}

// Package is a sales unit: one can holds Amount ContentUnit (e.g. 400 g).
type Package struct {
	Unit        quantity.Unit // can, pack, bunch
	Amount      *big.Rat
	ContentUnit quantity.Unit // g, ml or piece
}

// Ingredient is a catalog entry. HouseholdID is empty for built-ins.
type Ingredient struct {
	ID            string
	HouseholdID   string
	Name          Names
	Synonyms      []string
	Dimension     quantity.Dimension // how it is measured on shopping lists
	Category      string
	GramsPerPiece *big.Rat
	DensityGPerML *big.Rat
	Packages      []Package
	Allergens     []string
	ExcludesDiets []string // diet tags this ingredient violates
	Purchased     bool     // false for tap water and the like
	Retired       bool     // built-in removed from the catalog; kept for old recipes
	Version       int64
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Builtin reports whether the ingredient ships with GoMnom.
func (i Ingredient) Builtin() bool { return i.HouseholdID == "" }

// Facts returns the conversion factors of the ingredient. An ingredient
// can be sold in several sizes per unit (a 200 g and a 500 g pack); "1 pack"
// in a recipe means the first one listed, the default size.
func (i Ingredient) Facts() quantity.Facts {
	f := quantity.Facts{DensityGPerML: i.DensityGPerML, GramsPerPiece: i.GramsPerPiece}
	done := map[quantity.Unit]bool{}
	for _, p := range i.Packages {
		if done[p.Unit] {
			continue
		}
		done[p.Unit] = true
		switch p.ContentUnit {
		case quantity.Gram:
			if f.PackageGrams == nil {
				f.PackageGrams = map[quantity.Unit]*big.Rat{}
			}
			f.PackageGrams[p.Unit] = p.Amount
		case quantity.Milliliter:
			if f.PackageML == nil {
				f.PackageML = map[quantity.Unit]*big.Rat{}
			}
			f.PackageML[p.Unit] = p.Amount
		case quantity.Piece:
			if i.GramsPerPiece != nil {
				if f.PackageGrams == nil {
					f.PackageGrams = map[quantity.Unit]*big.Rat{}
				}
				f.PackageGrams[p.Unit] = new(big.Rat).Mul(p.Amount, i.GramsPerPiece)
			}
		}
	}
	return f
}

// Accepts reports whether a quantity in unit can be expressed for this
// ingredient: either the unit has the ingredient's dimension or the
// ingredient's facts convert it to mass.
func (i Ingredient) Accepts(unit quantity.Unit) bool {
	if !unit.Valid() {
		return false
	}
	if !unit.NeedsAmount() || unit == quantity.Pinch {
		return true
	}
	q := quantity.Quantity{Amount: big.NewRat(1, 1), Unit: unit}
	if b := q.Base(); b.Unit.Dimension() == i.Dimension && (b.Unit == quantity.Gram || b.Unit == quantity.Milliliter || b.Unit == quantity.Piece) {
		return true
	}
	_, err := q.ToMass(i.Facts())
	return err == nil
}

// SuitableFor reports whether the ingredient fits all diet tags.
func (i Ingredient) SuitableFor(diets []string) bool {
	for _, d := range diets {
		if slices.Contains(i.ExcludesDiets, d) {
			return false
		}
	}
	return true
}

// Validate normalizes in place and checks an ingredient. Field names are
// JSON pointers of the API representation.
func Validate(i *Ingredient) error {
	var errs household.ValidationError
	add := func(field, msg string) { errs = append(errs, household.FieldError{Field: field, Message: msg}) }

	i.Name.De, i.Name.En = strings.TrimSpace(i.Name.De), strings.TrimSpace(i.Name.En)
	if i.Name.De == "" && i.Name.En == "" {
		add("/name", "give a German or English name")
	}
	for lang, n := range map[string]string{"de": i.Name.De, "en": i.Name.En} {
		if utf8.RuneCountInString(n) > maxNameLen || strings.ContainsAny(n, "\n\r\t") {
			add("/name/"+lang, fmt.Sprintf("must be at most %d characters on one line", maxNameLen))
		}
	}
	syn := make([]string, 0, len(i.Synonyms))
	for _, s := range i.Synonyms {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			continue
		}
		if utf8.RuneCountInString(s) > maxSynonymLen || strings.ContainsAny(s, "\n\r\t") {
			add("/synonyms", fmt.Sprintf("each synonym must be at most %d characters on one line", maxSynonymLen))
			break
		}
		syn = append(syn, s)
	}
	slices.Sort(syn)
	i.Synonyms = slices.Compact(syn)
	if len(i.Synonyms) > maxSynonyms {
		add("/synonyms", fmt.Sprintf("at most %d synonyms", maxSynonyms))
	}
	if !slices.Contains([]quantity.Dimension{quantity.Mass, quantity.Volume, quantity.Count}, i.Dimension) {
		add("/dimension", "must be mass, volume or count")
	}
	if !slices.Contains(Categories, i.Category) {
		add("/category", "unknown category")
	}
	if !positiveFactor(i.GramsPerPiece, maxPerPiece) {
		add("/gramsPerPiece", fmt.Sprintf("must be greater than 0 and at most %d", maxPerPiece))
	}
	if !positiveFactor(i.DensityGPerML, maxDensity) {
		add("/densityGPerMl", fmt.Sprintf("must be greater than 0 and at most %d", maxDensity))
	}
	if len(i.Packages) > maxPackages {
		add("/packages", fmt.Sprintf("at most %d packages", maxPackages))
	}
	seen := map[string]bool{}
	for n, p := range i.Packages {
		field := fmt.Sprintf("/packages/%d", n)
		if p.Unit != quantity.Can && p.Unit != quantity.Pack && p.Unit != quantity.Bunch {
			add(field+"/unit", "must be can, pack or bunch")
		} else if k := string(p.Unit) + "|" + string(p.ContentUnit) + "|" + p.Amount.RatString(); p.Amount != nil && seen[k] {
			add(field, "duplicate package size")
		}
		if p.Amount != nil {
			seen[string(p.Unit)+"|"+string(p.ContentUnit)+"|"+p.Amount.RatString()] = true
		}
		if p.ContentUnit != quantity.Gram && p.ContentUnit != quantity.Milliliter && p.ContentUnit != quantity.Piece {
			add(field+"/contentUnit", "must be g, ml or piece")
		}
		if !positiveFactor(p.Amount, 100_000) || p.Amount == nil {
			add(field+"/amount", "must be greater than 0")
		}
	}
	var err error
	if i.Allergens, err = household.ValidateAllergens(i.Allergens); err != nil {
		add("/allergens", "unknown allergen")
	}
	i.ExcludesDiets = normalize(i.ExcludesDiets)
	for _, d := range i.ExcludesDiets {
		if !slices.Contains(household.DietTags, d) {
			add("/excludesDiets", fmt.Sprintf("unknown diet %q", d))
		}
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// positiveFactor accepts nil (unknown) or a value in (0, limit].
func positiveFactor(v *big.Rat, limit int64) bool {
	if v == nil {
		return true
	}
	return v.Sign() > 0 && v.Cmp(big.NewRat(limit, 1)) <= 0
}

func normalize(list []string) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// File formats of seed/catalog.json.
type fileCatalog struct {
	License     string     `json:"license"`
	Note        string     `json:"note"`
	Version     int        `json:"version"`
	Ingredients []fileItem `json:"ingredients"`
}

type fileItem struct {
	ID            string        `json:"id"`
	Name          Names         `json:"name"`
	Synonyms      []string      `json:"synonyms"`
	Dimension     string        `json:"dimension"`
	Category      string        `json:"category"`
	GramsPerPiece *string       `json:"gramsPerPiece"`
	DensityGPerML *string       `json:"densityGPerMl"`
	Packages      []filePackage `json:"packages"`
	Allergens     []string      `json:"allergens"`
	ExcludesDiets []string      `json:"excludesDiets"`
	Purchased     bool          `json:"purchased"`
}

type filePackage struct {
	Unit        string `json:"unit"`
	Amount      string `json:"amount"`
	ContentUnit string `json:"contentUnit"`
}

// ParseRat reads an optional exact factor ("110", "23/25", "0.92").
func ParseRat(s *string) (*big.Rat, error) {
	if s == nil {
		return nil, nil
	}
	v, ok := new(big.Rat).SetString(strings.TrimSpace(*s))
	if !ok || strings.ContainsAny(*s, "eE") {
		return nil, fmt.Errorf("invalid number %q", *s)
	}
	return v, nil
}

// Builtin parses and validates the embedded catalog. The returned digest
// changes whenever the file changes, so startup can skip unchanged syncs.
func Builtin() ([]Ingredient, string, error) {
	return parseCatalog(seed.Catalog)
}

func parseCatalog(raw []byte) ([]Ingredient, string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var file fileCatalog
	if err := dec.Decode(&file); err != nil {
		return nil, "", fmt.Errorf("catalog: %w", err)
	}
	if file.License != "CC0-1.0" {
		return nil, "", fmt.Errorf("catalog: unexpected license %q", file.License)
	}
	out := make([]Ingredient, 0, len(file.Ingredients))
	ids := map[string]bool{}
	for _, it := range file.Ingredients {
		if it.ID == "" || ids[it.ID] || strings.ToLower(it.ID) != it.ID || strings.ContainsAny(it.ID, " -/") {
			return nil, "", fmt.Errorf("catalog: bad or duplicate id %q", it.ID)
		}
		ids[it.ID] = true
		ing := Ingredient{ID: it.ID, Name: it.Name, Synonyms: it.Synonyms, Dimension: quantity.Dimension(it.Dimension),
			Category: it.Category, Allergens: it.Allergens, ExcludesDiets: it.ExcludesDiets, Purchased: it.Purchased, Version: 1}
		var err error
		if ing.GramsPerPiece, err = ParseRat(it.GramsPerPiece); err != nil {
			return nil, "", fmt.Errorf("catalog %s: %w", it.ID, err)
		}
		if ing.DensityGPerML, err = ParseRat(it.DensityGPerML); err != nil {
			return nil, "", fmt.Errorf("catalog %s: %w", it.ID, err)
		}
		for _, p := range it.Packages {
			a, err := quantity.ParseAmount(p.Amount)
			if err != nil {
				return nil, "", fmt.Errorf("catalog %s: %w", it.ID, err)
			}
			ing.Packages = append(ing.Packages, Package{Unit: quantity.Unit(p.Unit), Amount: a, ContentUnit: quantity.Unit(p.ContentUnit)})
		}
		if err := Validate(&ing); err != nil {
			return nil, "", fmt.Errorf("catalog %s: %w", it.ID, err)
		}
		if ing.Name.De == "" || ing.Name.En == "" {
			return nil, "", fmt.Errorf("catalog %s: built-ins need German and English names", it.ID)
		}
		out = append(out, ing)
	}
	sum := sha256.Sum256(raw)
	return out, hex.EncodeToString(sum[:]), nil
}
