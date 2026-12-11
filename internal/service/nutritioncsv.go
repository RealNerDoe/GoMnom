// SPDX-License-Identifier: MPL-2.0

package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/RealNerDoe/GoMnom/internal/estimate"
	"github.com/RealNerDoe/GoMnom/internal/storage"
	"github.com/RealNerDoe/GoMnom/seed"
)

// EnteredViaBundled marks instance nutrition data that ships with GoMnom
// (seed/nutrition.csv). An operator import replaces it and is never
// overwritten by it.
const EnteredViaBundled = "bundled"

// NutritionCSVColumn maps a nutrient to its CSV column name.
func NutritionCSVColumn(nutrient string) string {
	if nutrient == "saturatedFat" {
		return "saturated_fat"
	}
	return nutrient
}

// ParseNutritionCSV reads nutrition data per 100 g. The header needs
// ingredient_id and any nutrient columns (kcal, protein, fat,
// saturated_fat, carbs, sugar, fiber, salt); source_ref, basis, source and
// as_of are optional per row, source_name is ignored. Empty cells are
// unknown values.
func ParseNutritionCSV(r io.Reader) ([]NutritionRow, error) {
	cr := csv.NewReader(r)
	cr.TrimLeadingSpace = true
	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("read header: %w", err)
	}
	col := map[string]int{}
	for i, h := range header {
		h = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))
		known := slices.ContainsFunc(estimate.Nutrients, func(n string) bool { return NutritionCSVColumn(n) == h })
		switch {
		case known, slices.Contains([]string{"ingredient_id", "source_ref", "basis", "source", "as_of", "source_name"}, h):
		default:
			return nil, fmt.Errorf("unknown column %q", h)
		}
		col[h] = i
	}
	if _, ok := col["ingredient_id"]; !ok {
		return nil, errors.New("column ingredient_id is missing")
	}
	cell := func(rec []string, name string) string {
		if i, ok := col[name]; ok {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	var rows []NutritionRow
	for line := 2; ; line++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		row := NutritionRow{
			IngredientID: cell(rec, "ingredient_id"), SourceRef: cell(rec, "source_ref"),
			Basis: cell(rec, "basis"), Source: cell(rec, "source"), AsOf: cell(rec, "as_of"),
			Per100g: map[string]*float64{},
		}
		for _, k := range estimate.Nutrients {
			s := cell(rec, NutritionCSVColumn(k))
			if s == "" {
				continue
			}
			v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
			if err != nil {
				return nil, fmt.Errorf("line %d, %s: %q is not a number", line, k, s)
			}
			row.Per100g[k] = &v
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, errors.New("the file has no data rows")
	}
	return rows, nil
}

// syncBundledNutrition writes the nutrition data that ships with GoMnom
// when it changed since the last start. It never replaces data from an
// operator import, and removes bundled rows that left the file.
func (s *Service) syncBundledNutrition(ctx context.Context) error {
	sum := sha256.Sum256(seed.Nutrition)
	digest := hex.EncodeToString(sum[:])
	rows, err := ParseNutritionCSV(bytes.NewReader(seed.Nutrition))
	if err != nil {
		return fmt.Errorf("bundled nutrition data: %w", err)
	}
	now := s.now()
	written := 0
	err = s.db.WithTx(ctx, func(tx *sql.Tx) error {
		cur, err := storage.NutritionDigest(ctx, tx)
		if err != nil || cur == digest {
			return err
		}
		via, err := storage.InstanceNutritionVia(ctx, tx)
		if err != nil {
			return err
		}
		inFile := map[string]bool{}
		for i, r := range rows {
			inFile[r.IngredientID] = true
			if v, ok := via[r.IngredientID]; ok && v != EnteredViaBundled {
				continue // the operator's own data wins
			}
			ing, err := storage.GetIngredient(ctx, tx, "", r.IngredientID)
			if err != nil || !ing.Builtin() {
				return fmt.Errorf("bundled nutrition data, row %d: unknown built-in ingredient %q", i+1, r.IngredientID)
			}
			n, err := validNutrition(NutritionInput{Per100g: r.Per100g, Basis: r.Basis, Source: r.Source, SourceRef: r.SourceRef, AsOf: r.AsOf},
				fmt.Sprintf("row %d", i+1))
			if err != nil {
				return fmt.Errorf("bundled nutrition data: %w", err)
			}
			n.EnteredVia = EnteredViaBundled
			if err := storage.UpsertNutrition(ctx, tx, storage.NutritionEntry{IngredientID: r.IngredientID, Nutrition: n, UpdatedAt: now}); err != nil {
				return err
			}
			written++
		}
		for id, v := range via {
			if v == EnteredViaBundled && !inFile[id] {
				if err := storage.DeleteNutrition(ctx, tx, "", id); err != nil {
					return err
				}
			}
		}
		return storage.SetNutritionDigest(ctx, tx, digest)
	})
	if err == nil && written > 0 {
		s.log.InfoContext(ctx, "bundled nutrition data updated", "ingredients", written)
	}
	return err
}
