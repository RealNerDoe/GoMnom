// SPDX-License-Identifier: MPL-2.0

package quantity

import (
	"errors"
	"math/big"
	"testing"
)

func rat(s string) *big.Rat {
	v, ok := new(big.Rat).SetString(s)
	if !ok {
		panic(s)
	}
	return v
}

func TestParseAmount(t *testing.T) {
	cases := map[string]string{
		"2": "2", "1.5": "3/2", "1,5": "3/2", "1/2": "1/2", "1 1/2": "3/2", "½": "1/2",
		"1½": "3/2", "1 ½": "3/2", "⅓": "1/3", "2 ¾": "11/4", ".5": "1/2", "0,25": "1/4", " 3 ": "3",
	}
	for in, want := range cases {
		got, err := ParseAmount(in)
		if err != nil || got.Cmp(rat(want)) != 0 {
			t.Errorf("ParseAmount(%q) = %v, %v; want %s", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "abc", "1/0", "-1", "2-3", "1e3", "1/2/3", "1..5", "1,5,5", "1/-2", "9999999", "1.5.5"} {
		if _, err := ParseAmount(bad); err == nil {
			t.Errorf("ParseAmount(%q) accepted", bad)
		}
	}
}

func TestParseQuantity(t *testing.T) {
	cases := map[string]string{
		"200 g": "200 g", "1,5 kg": "3/2 kg", "1 ½ EL": "3/2 tbsp", "2 TL": "2 tsp", "3": "3 piece",
		"2 Stück": "2 piece", "1 Dose": "1 can", "1 Prise": "1 pinch", "Prise": "1 pinch",
		"nach Geschmack": "to_taste", "250ml": "250 ml", "1 Bund": "1 bunch", "2 tbsp.": "2 tbsp",
	}
	for in, want := range cases {
		q, err := ParseQuantity(in)
		got := string(q.Unit)
		if q.Amount != nil {
			got = q.Amount.RatString() + " " + got
		}
		if err != nil || got != want {
			t.Errorf("ParseQuantity(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := ParseQuantity("2 Handvoll"); !errors.Is(err, ErrUnknownUnit) {
		t.Errorf("unknown unit: %v", err)
	}
	if _, err := ParseQuantity("0 g"); err == nil {
		t.Error("zero amount accepted")
	}
}

func TestBaseScaleAdd(t *testing.T) {
	q, _ := New("1.5", Kilogram)
	if b := q.Base(); b.Unit != Gram || b.Amount.Cmp(rat("1500")) != 0 {
		t.Fatalf("base %v", b)
	}
	tbsp, _ := New("1", Tablespoon)
	if b := tbsp.Base(); b.Unit != Milliliter || b.Amount.Cmp(rat("15")) != 0 {
		t.Fatalf("tbsp base %v", b)
	}
	third, _ := New("1/3", Teaspoon)
	if s := third.Scale(rat("3")); s.Amount.Cmp(rat("1")) != 0 {
		t.Fatalf("1/3 tsp × 3 = %v (no float drift allowed)", s)
	}
	sum, ok := Add(q, mustQ(t, "250", Gram))
	if !ok || sum.Amount.Cmp(rat("1750")) != 0 || sum.Unit != Gram {
		t.Fatalf("1.5 kg + 250 g = %v %v", sum, ok)
	}
	if _, ok := Add(mustQ(t, "2", Piece), mustQ(t, "100", Gram)); ok {
		t.Fatal("pieces and grams must not be added without a factor")
	}
	if _, ok := Add(mustQ(t, "1", Can), mustQ(t, "1", Can)); !ok {
		t.Fatal("cans add up")
	}
}

func mustQ(t *testing.T, a string, u Unit) Quantity {
	t.Helper()
	q, err := New(a, u)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func TestToMass(t *testing.T) {
	onion := Facts{GramsPerPiece: rat("110")}
	if g, err := mustQ(t, "2", Piece).ToMass(onion); err != nil || g.Amount.Cmp(rat("220")) != 0 {
		t.Fatalf("2 onions: %v %v", g, err)
	}
	if _, err := mustQ(t, "2", Piece).ToMass(Facts{}); !errors.Is(err, ErrNotConvertible) {
		t.Fatalf("pieces without factor: %v", err)
	}
	oil := Facts{DensityGPerML: rat("23/25")} // 0.92 g/ml
	if g, err := mustQ(t, "2", Tablespoon).ToMass(oil); err != nil || g.Amount.Cmp(rat("138/5")) != 0 {
		t.Fatalf("2 tbsp oil: %v %v", g, err)
	}
	if _, err := mustQ(t, "100", Milliliter).ToMass(Facts{}); !errors.Is(err, ErrNotConvertible) {
		t.Fatal("volume to mass needs a density")
	}
	tomatoes := Facts{PackageGrams: map[Unit]*big.Rat{Can: rat("400")}}
	if g, err := mustQ(t, "2", Can).ToMass(tomatoes); err != nil || g.Amount.Cmp(rat("800")) != 0 {
		t.Fatalf("2 cans: %v %v", g, err)
	}
	cream := Facts{PackageML: map[Unit]*big.Rat{Pack: rat("200")}, DensityGPerML: rat("1")}
	if g, err := mustQ(t, "1", Pack).ToMass(cream); err != nil || g.Amount.Cmp(rat("200")) != 0 {
		t.Fatalf("1 pack cream: %v %v", g, err)
	}
	if _, err := (Quantity{Unit: ToTaste}).ToMass(oil); !errors.Is(err, ErrNotConvertible) {
		t.Fatal("to taste has no mass")
	}
}

func TestFormatAndStorage(t *testing.T) {
	cases := map[string]string{"2": "2", "3/2": "1.5", "1/4": "0.25", "1/3": "1/3", "4/3": "1 1/3", "7/8": "7/8", "123/100": "1.23"}
	for in, want := range cases {
		if got := FormatAmount(rat(in)); got != want {
			t.Errorf("FormatAmount(%s) = %q, want %q", in, got, want)
		}
	}
	a, err := UnmarshalAmount(MarshalAmount(rat("7/3")))
	if err != nil || a.Cmp(rat("7/3")) != 0 {
		t.Fatalf("round trip: %v %v", a, err)
	}
	if _, err := UnmarshalAmount("x"); err == nil {
		t.Fatal("bad stored amount accepted")
	}
}

func FuzzParseQuantity(f *testing.F) {
	for _, s := range []string{"200 g", "1 ½ EL", "1,5 kg", "nach Geschmack", "1/0", "⅞", "1e309", "999999999 kg", "½½½"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		q, err := ParseQuantity(s)
		if err != nil {
			return
		}
		if !q.Unit.Valid() {
			t.Fatalf("invalid unit %q from %q", q.Unit, s)
		}
		if q.Unit.NeedsAmount() {
			if q.Amount == nil || q.Amount.Sign() <= 0 || q.Amount.Cmp(big.NewRat(maxAmount, 1)) > 0 {
				t.Fatalf("amount %v out of range from %q", q.Amount, s)
			}
			// Formatting and storage must never panic and must round-trip.
			_ = FormatAmount(q.Amount)
			back, err := UnmarshalAmount(MarshalAmount(q.Amount))
			if err != nil || back.Cmp(q.Amount) != 0 {
				t.Fatalf("storage round trip failed for %q", s)
			}
		}
	})
}
