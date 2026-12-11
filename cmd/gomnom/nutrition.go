// SPDX-License-Identifier: MPL-2.0

package main

import (
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/RealNerDoe/GoMnom/internal/estimate"
	"github.com/RealNerDoe/GoMnom/internal/service"
)

const nutritionUsage = `usage: gomnom nutrition import --source <name> [--as-of YYYY-MM]
                               [--basis official|manufacturer|estimated] <file.csv>

The CSV needs a header with ingredient_id and any of: kcal, protein, fat,
saturated_fat, carbs, sugar, fiber, salt (per 100 g) and source_ref. Empty
cells are unknown values. --basis defaults to official (ADR 0018). Data with
license obligations stays with the operator; it is never bundled with GoMnom`

// csvColumn maps a nutrient to its CSV column name.
func csvColumn(nutrient string) string {
	if nutrient == "saturatedFat" {
		return "saturated_fat"
	}
	return nutrient
}

// cmdNutrition imports instance-wide nutrition data for built-ins.
func cmdNutrition(args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] != "import" {
		return errors.New(nutritionUsage)
	}
	fs := flag.NewFlagSet("nutrition import", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	source := fs.String("source", "", "data source, e.g. USDA FoodData Central")
	asOf := fs.String("as-of", "", "date or month of the data")
	basis := fs.String("basis", "official", "official, manufacturer or estimated")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 1 || *source == "" {
		return errors.New(nutritionUsage)
	}
	f, err := os.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	defer f.Close()
	rows, err := readNutritionCSV(f)
	if err != nil {
		return err
	}
	return withService(func(ctx context.Context, svc *service.Service) error {
		if err := svc.SyncCatalog(ctx); err != nil {
			return err
		}
		n, err := svc.ImportNutritionAsOperator(ctx, *source, *asOf, *basis, rows)
		if err != nil {
			return describe(err)
		}
		fmt.Fprintf(stdout, "imported nutrition data for %d ingredients from %q\n", n, *source)
		return nil
	})
}

func readNutritionCSV(r io.Reader) ([]service.NutritionRow, error) {
	cr := csv.NewReader(r)
	cr.TrimLeadingSpace = true
	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("read header: %w", err)
	}
	col := map[string]int{}
	for i, h := range header {
		h = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))
		known := slices.ContainsFunc(estimate.Nutrients, func(n string) bool { return csvColumn(n) == h })
		if h != "ingredient_id" && h != "source_ref" && !known {
			return nil, fmt.Errorf("unknown column %q", h)
		}
		col[h] = i
	}
	if _, ok := col["ingredient_id"]; !ok {
		return nil, errors.New("column ingredient_id is missing")
	}
	var rows []service.NutritionRow
	for line := 2; ; line++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		row := service.NutritionRow{IngredientID: strings.TrimSpace(rec[col["ingredient_id"]]), Per100g: map[string]*float64{}}
		if i, ok := col["source_ref"]; ok {
			row.SourceRef = strings.TrimSpace(rec[i])
		}
		for _, k := range estimate.Nutrients {
			i, ok := col[csvColumn(k)]
			if !ok || strings.TrimSpace(rec[i]) == "" {
				continue
			}
			v, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(rec[i]), ",", ".", 1), 64)
			if err != nil {
				return nil, fmt.Errorf("line %d, %s: %q is not a number", line, k, rec[i])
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
