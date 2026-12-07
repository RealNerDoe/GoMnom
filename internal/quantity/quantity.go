// SPDX-License-Identifier: MPL-2.0

// Package quantity handles amounts and units of ingredients exactly: amounts
// are rational numbers (math/big.Rat), so scaling a recipe from 2 to 3
// servings or adding up 1/3 teaspoons never drifts like floats would.
//
// Units belong to a dimension (mass, volume, count). Conversion within a
// dimension uses fixed factors (1 kg = 1000 g, 1 tbsp = 15 ml). Conversion
// across dimensions needs ingredient facts (density, grams per piece,
// package size) and is refused without them.
package quantity

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// Dimension groups units that convert by a fixed factor.
type Dimension string

// Dimensions.
const (
	Mass   Dimension = "mass"   // base unit g
	Volume Dimension = "volume" // base unit ml
	Count  Dimension = "count"  // base unit piece
	None   Dimension = "none"   // "to taste": no amount
)

// Unit is a canonical unit identifier as used in the API.
type Unit string

// Units. Package-like units (can, pack, bunch) are counts of their own;
// they convert to mass or volume only via an ingredient's package size.
const (
	Gram       Unit = "g"
	Kilogram   Unit = "kg"
	Milliliter Unit = "ml"
	Liter      Unit = "l"
	Teaspoon   Unit = "tsp"
	Tablespoon Unit = "tbsp"
	Piece      Unit = "piece"
	Can        Unit = "can"
	Pack       Unit = "pack"
	Bunch      Unit = "bunch"
	Pinch      Unit = "pinch"
	ToTaste    Unit = "to_taste"
)

type unitInfo struct {
	dim    Dimension
	toBase *big.Rat // factor to the dimension's base unit; nil if none
	base   Unit
}

func r(a, b int64) *big.Rat { return big.NewRat(a, b) }

var units = map[Unit]unitInfo{
	Gram:       {Mass, r(1, 1), Gram},
	Kilogram:   {Mass, r(1000, 1), Gram},
	Milliliter: {Volume, r(1, 1), Milliliter},
	Liter:      {Volume, r(1000, 1), Milliliter},
	Teaspoon:   {Volume, r(5, 1), Milliliter},
	Tablespoon: {Volume, r(15, 1), Milliliter},
	Piece:      {Count, r(1, 1), Piece},
	Can:        {Count, nil, Can},
	Pack:       {Count, nil, Pack},
	Bunch:      {Count, nil, Bunch},
	Pinch:      {None, nil, Pinch},
	ToTaste:    {None, nil, ToTaste},
}

// Units lists all units in a stable order.
var Units = []Unit{Gram, Kilogram, Milliliter, Liter, Teaspoon, Tablespoon, Piece, Can, Pack, Bunch, Pinch, ToTaste}

// Valid reports whether u is a known unit.
func (u Unit) Valid() bool { _, ok := units[u]; return ok }

// Dimension returns the unit's dimension.
func (u Unit) Dimension() Dimension { return units[u].dim }

// NeedsAmount reports whether a quantity in this unit must have an amount.
func (u Unit) NeedsAmount() bool { return u != ToTaste }

// Quantity is an exact amount in a unit. Amount is nil for "to taste".
type Quantity struct {
	Amount *big.Rat
	Unit   Unit
}

// Errors.
var (
	ErrUnknownUnit    = errors.New("unknown unit")
	ErrInvalidAmount  = errors.New("invalid amount")
	ErrNotConvertible = errors.New("units cannot be converted without ingredient data")
)

// New builds a quantity from an amount string and a unit.
func New(amount string, unit Unit) (Quantity, error) {
	if !unit.Valid() {
		return Quantity{}, fmt.Errorf("%w %q", ErrUnknownUnit, unit)
	}
	if !unit.NeedsAmount() {
		return Quantity{Unit: unit}, nil
	}
	a, err := ParseAmount(amount)
	if err != nil {
		return Quantity{}, err
	}
	if a.Sign() <= 0 {
		return Quantity{}, fmt.Errorf("%w: must be positive", ErrInvalidAmount)
	}
	return Quantity{Amount: a, Unit: unit}, nil
}

// Scale multiplies the amount by factor (e.g. 3/2 for 2→3 servings).
func (q Quantity) Scale(factor *big.Rat) Quantity {
	if q.Amount == nil {
		return q
	}
	return Quantity{Amount: new(big.Rat).Mul(q.Amount, factor), Unit: q.Unit}
}

// Base converts to the base unit of the dimension (g, ml, piece). Units
// without a fixed factor (can, pack, bunch, pinch) are returned unchanged.
func (q Quantity) Base() Quantity {
	info := units[q.Unit]
	if q.Amount == nil || info.toBase == nil {
		return q
	}
	return Quantity{Amount: new(big.Rat).Mul(q.Amount, info.toBase), Unit: info.base}
}

// Facts are ingredient-specific conversion factors; nil means unknown.
type Facts struct {
	DensityGPerML *big.Rat          // mass per volume
	GramsPerPiece *big.Rat          // e.g. one onion ≈ 110 g
	PackageGrams  map[Unit]*big.Rat // e.g. can → 400 g (drained weight is a separate ingredient state)
	PackageML     map[Unit]*big.Rat // e.g. pack → 200 ml cream
}

// ToMass converts q to grams, using facts where the dimension differs.
func (q Quantity) ToMass(f Facts) (Quantity, error) {
	b := q.Base()
	if b.Amount == nil {
		return q, ErrNotConvertible
	}
	switch b.Unit {
	case Gram:
		return b, nil
	case Milliliter:
		if f.DensityGPerML != nil {
			return Quantity{Amount: new(big.Rat).Mul(b.Amount, f.DensityGPerML), Unit: Gram}, nil
		}
	case Piece:
		if f.GramsPerPiece != nil {
			return Quantity{Amount: new(big.Rat).Mul(b.Amount, f.GramsPerPiece), Unit: Gram}, nil
		}
	case Can, Pack, Bunch:
		if g := f.PackageGrams[b.Unit]; g != nil {
			return Quantity{Amount: new(big.Rat).Mul(b.Amount, g), Unit: Gram}, nil
		}
		if ml := f.PackageML[b.Unit]; ml != nil && f.DensityGPerML != nil {
			return Quantity{Amount: new(big.Rat).Mul(new(big.Rat).Mul(b.Amount, ml), f.DensityGPerML), Unit: Gram}, nil
		}
	}
	return q, ErrNotConvertible
}

// Add sums quantities of the same base unit; ok is false otherwise.
func Add(a, b Quantity) (Quantity, bool) {
	ab, bb := a.Base(), b.Base()
	if ab.Amount == nil || bb.Amount == nil || ab.Unit != bb.Unit {
		return Quantity{}, false
	}
	return Quantity{Amount: new(big.Rat).Add(ab.Amount, bb.Amount), Unit: ab.Unit}, true
}

// String renders "1 1/2 tbsp"-style text for logs and tests.
func (q Quantity) String() string {
	if q.Amount == nil {
		return string(q.Unit)
	}
	return FormatAmount(q.Amount) + " " + string(q.Unit)
}

// MarshalAmount encodes an amount for storage ("3/2", "200").
func MarshalAmount(a *big.Rat) string {
	if a == nil {
		return ""
	}
	return a.RatString()
}

// UnmarshalAmount decodes a stored amount.
func UnmarshalAmount(s string) (*big.Rat, error) {
	if s == "" {
		return nil, nil
	}
	a, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, fmt.Errorf("%w %q", ErrInvalidAmount, s)
	}
	return a, nil
}

// FormatAmount renders an amount as a decimal with at most two decimal
// places where exact enough, otherwise as a (mixed) fraction: 0.5, 1.25,
// "1 1/3".
func FormatAmount(a *big.Rat) string {
	if a.IsInt() {
		return a.Num().String()
	}
	// Exact in two decimals (denominator divides 100)?
	if new(big.Int).Mod(big.NewInt(100), a.Denom()).Sign() == 0 {
		return strings.TrimRight(strings.TrimRight(a.FloatString(2), "0"), ".")
	}
	whole := new(big.Int).Quo(a.Num(), a.Denom())
	rest := new(big.Rat).Sub(a, new(big.Rat).SetInt(whole))
	if whole.Sign() == 0 {
		return rest.RatString()
	}
	return whole.String() + " " + rest.RatString()
}
