// SPDX-License-Identifier: MPL-2.0

package quantity

import (
	"fmt"
	"math/big"
	"strings"
	"unicode"
)

// Amount input limits keep parsing cheap and values sane.
const (
	maxAmountLen = 32
	maxAmount    = 1_000_000
)

var vulgarFractions = map[rune]*big.Rat{
	'½': r(1, 2), '⅓': r(1, 3), '⅔': r(2, 3), '¼': r(1, 4), '¾': r(3, 4),
	'⅕': r(1, 5), '⅖': r(2, 5), '⅗': r(3, 5), '⅘': r(4, 5), '⅙': r(1, 6), '⅚': r(5, 6),
	'⅛': r(1, 8), '⅜': r(3, 8), '⅝': r(5, 8), '⅞': r(7, 8),
}

// ParseAmount reads "2", "1.5", "1,5", "1/2", "1 1/2", "½", "1½".
// Ranges ("2-3") are rejected; the caller decides how to handle them.
func ParseAmount(s string) (*big.Rat, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > maxAmountLen {
		return nil, fmt.Errorf("%w %q", ErrInvalidAmount, s)
	}
	total := new(big.Rat)
	for _, part := range strings.Fields(splitVulgar(s)) {
		v, err := parsePart(part)
		if err != nil {
			return nil, fmt.Errorf("%w %q", ErrInvalidAmount, s)
		}
		total.Add(total, v)
	}
	if total.Cmp(big.NewRat(maxAmount, 1)) > 0 {
		return nil, fmt.Errorf("%w %q: too large", ErrInvalidAmount, s)
	}
	return total, nil
}

// splitVulgar puts a space before vulgar fraction characters so "1½"
// becomes "1 ½".
func splitVulgar(s string) string {
	var b strings.Builder
	for _, c := range s {
		if _, ok := vulgarFractions[c]; ok {
			b.WriteRune(' ')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func parsePart(p string) (*big.Rat, error) {
	rs := []rune(p)
	if len(rs) == 1 {
		if v, ok := vulgarFractions[rs[0]]; ok {
			return new(big.Rat).Set(v), nil
		}
	}
	if num, den, ok := strings.Cut(p, "/"); ok {
		n, ok1 := new(big.Int).SetString(num, 10)
		d, ok2 := new(big.Int).SetString(den, 10)
		if !ok1 || !ok2 || d.Sign() <= 0 || n.Sign() < 0 || !digitsOnly(num) || !digitsOnly(den) {
			return nil, ErrInvalidAmount
		}
		return new(big.Rat).SetFrac(n, d), nil
	}
	p = strings.Replace(p, ",", ".", 1)
	if !decimalLike(p) {
		return nil, ErrInvalidAmount
	}
	v, ok := new(big.Rat).SetString(p)
	if !ok || v.Sign() < 0 {
		return nil, ErrInvalidAmount
	}
	return v, nil
}

func digitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func decimalLike(s string) bool {
	whole, frac, hasDot := strings.Cut(s, ".")
	if !digitsOnly(whole) && (!hasDot || whole != "") {
		return false
	}
	return !hasDot || digitsOnly(frac)
}

// unitAliases maps written units (German and English, lower case) to units.
var unitAliases = map[string]Unit{
	"g": Gram, "gr": Gram, "gramm": Gram, "gram": Gram, "grams": Gram,
	"kg": Kilogram, "kilo": Kilogram, "kilogramm": Kilogram, "kilogram": Kilogram,
	"ml": Milliliter, "milliliter": Milliliter, "millilitre": Milliliter, //nolint:misspell // British spelling is valid input
	"l": Liter, "liter": Liter, "litre": Liter, //nolint:misspell // British spelling is valid input
	"tl": Teaspoon, "teelöffel": Teaspoon, "tsp": Teaspoon, "teaspoon": Teaspoon, "teaspoons": Teaspoon,
	"el": Tablespoon, "esslöffel": Tablespoon, "tbsp": Tablespoon, "tablespoon": Tablespoon, "tablespoons": Tablespoon,
	"stück": Piece, "stk": Piece, "stck": Piece, "st": Piece, "piece": Piece, "pieces": Piece, "pcs": Piece, "pc": Piece,
	"dose": Can, "dosen": Can, "can": Can, "cans": Can, "tin": Can,
	"packung": Pack, "pck": Pack, "pkg": Pack, "päckchen": Pack, "pack": Pack, "package": Pack, "packet": Pack,
	"bund": Bunch, "bunch": Bunch,
	"prise": Pinch, "prisen": Pinch, "pinch": Pinch,
	"nach geschmack": ToTaste, "etwas": ToTaste, "to taste": ToTaste,
}

// ParseUnit resolves a written unit ("EL", "Esslöffel", "tbsp").
func ParseUnit(s string) (Unit, error) {
	key := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), ".")))
	if u, ok := unitAliases[key]; ok {
		return u, nil
	}
	if u := Unit(key); u.Valid() {
		return u, nil
	}
	return "", fmt.Errorf("%w %q", ErrUnknownUnit, s)
}

// ParseQuantity reads free text such as "200 g", "1 ½ EL", "2 Stück",
// "1 Prise" or "nach Geschmack". A missing unit means pieces.
func ParseQuantity(s string) (Quantity, error) {
	s = strings.TrimSpace(s)
	if u, err := ParseUnit(s); err == nil && !u.NeedsAmount() {
		return Quantity{Unit: u}, nil
	}
	// Split at the first letter: the amount is everything before it.
	idx := strings.IndexFunc(s, func(c rune) bool {
		_, vulgar := vulgarFractions[c]
		return unicode.IsLetter(c) && !vulgar
	})
	amount, unitText := s, ""
	if idx >= 0 {
		amount, unitText = s[:idx], s[idx:]
	}
	unit := Piece
	if strings.TrimSpace(unitText) != "" {
		u, err := ParseUnit(unitText)
		if err != nil {
			return Quantity{}, err
		}
		unit = u
	}
	if !unit.NeedsAmount() {
		return Quantity{Unit: unit}, nil
	}
	if unit == Pinch && strings.TrimSpace(amount) == "" {
		amount = "1"
	}
	return New(amount, unit)
}
