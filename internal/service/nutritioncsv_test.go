// SPDX-License-Identifier: MPL-2.0

package service

import (
	"bytes"
	"encoding/csv"
	"os"
	"strings"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/estimate"
	"github.com/RealNerDoe/GoMnom/internal/storage"
	"github.com/RealNerDoe/GoMnom/seed"
)

// Built-ins without bundled nutrition data: no source has a matching food.
var withoutBundledNutrition = map[string]bool{"smoked_tofu": true}

func TestBundledNutrition(t *testing.T) {
	e := newCycleEnv(t, 1, false)
	rows, err := ParseNutritionCSV(bytes.NewReader(seed.Nutrition))
	if err != nil {
		t.Fatal(err)
	}
	via, err := storage.InstanceNutritionVia(e.ctx, e.db.R)
	if err != nil {
		t.Fatal(err)
	}
	ings, err := storage.ListIngredients(e.ctx, e.db.R, e.hh)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range ings {
		if !i.Builtin() {
			continue
		}
		if _, ok := via[i.ID]; ok == withoutBundledNutrition[i.ID] {
			t.Errorf("%s: bundled data %v, expected %v", i.ID, ok, !withoutBundledNutrition[i.ID])
		}
	}
	if len(via) != len(rows) {
		t.Fatalf("%d rows synced, file has %d", len(via), len(rows))
	}

	// The generated file follows the mapping.
	raw, err := os.ReadFile("../../seed/nutrition-mapping.csv")
	if err != nil {
		t.Fatal(err)
	}
	mapping, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	extra, err := os.ReadFile("../../seed/nutrition-extra.csv")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(mapping) - 1 + bytes.Count(extra, []byte("\n")) - 1; n != len(rows) {
		t.Fatalf("mapping and extra rows: %d, nutrition.csv: %d; run make nutrition-data", n, len(rows))
	}
	for i, m := range mapping[1:] {
		r := rows[i]
		if r.IngredientID != m[0] || !strings.HasSuffix(r.SourceRef, " "+m[2]) || (m[3] == "substitute") != (r.Basis == estimate.BasisEstimated) {
			t.Fatalf("row %d: %+v does not match mapping %v; run make nutrition-data", i+1, r, m)
		}
	}

	// An operator import wins and survives a new sync.
	kcal := 41.0
	if _, err := e.svc.ImportNutritionAsOperator(e.ctx, "Eigene Messung", "2026-12", "official", []NutritionRow{
		{IngredientID: "onion", Per100g: map[string]*float64{"kcal": &kcal}},
	}); err != nil {
		t.Fatal(err)
	}
	// A bundled row that is no longer in the file is removed.
	gone := estimate.Nutrition{Per100g: map[string]float64{"kcal": 100}, Basis: estimate.BasisOfficial, Source: "old", SourceRef: "x", EnteredVia: EnteredViaBundled}
	if err := storage.UpsertNutrition(e.ctx, e.db.W, storage.NutritionEntry{IngredientID: "smoked_tofu", Nutrition: gone, UpdatedAt: e.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := storage.SetNutritionDigest(e.ctx, e.db.W, "outdated"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SyncCatalog(e.ctx); err != nil {
		t.Fatal(err)
	}
	nut, err := storage.EffectiveNutrition(e.ctx, e.db.R, e.hh)
	if err != nil {
		t.Fatal(err)
	}
	if n := nut["onion"]; n.EnteredVia != "operator" || n.Per100g["kcal"] != 41 || n.Source != "Eigene Messung" {
		t.Fatalf("operator data replaced: %+v", n)
	}
	if _, ok := nut["smoked_tofu"]; ok {
		t.Fatal("stale bundled row kept")
	}
	if n := nut["pumpkin"]; n.EnteredVia != EnteredViaBundled || n.SourceRef != "BLS G581000" || !strings.Contains(n.Source, "CC BY 4.0") {
		t.Fatalf("BLS row: %+v", n)
	}
}

func TestParseNutritionCSV(t *testing.T) {
	rows, err := ParseNutritionCSV(strings.NewReader("\ufeffingredient_id,kcal,saturated_fat,sugar,source,basis\nonion,40,\"0,04\",,Packung,manufacturer\n"))
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	r := rows[0]
	if *r.Per100g["kcal"] != 40 || *r.Per100g["saturatedFat"] != 0.04 || r.Per100g["sugar"] != nil || r.Source != "Packung" || r.Basis != "manufacturer" {
		t.Fatalf("%+v", r)
	}
	for _, bad := range []string{"kcal\n1\n", "ingredient_id,zinc\nonion,1\n", "ingredient_id,kcal\nonion,abc\n", "ingredient_id,kcal\n"} {
		if _, err := ParseNutritionCSV(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
