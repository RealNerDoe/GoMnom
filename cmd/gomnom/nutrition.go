// SPDX-License-Identifier: MPL-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/RealNerDoe/GoMnom/internal/service"
)

const nutritionUsage = `usage: gomnom nutrition import --source <name> [--as-of YYYY-MM]
                               [--basis official|manufacturer|estimated] <file.csv>

The CSV needs a header with ingredient_id and any of: kcal, protein, fat,
saturated_fat, carbs, sugar, fiber, salt (per 100 g) and source_ref; basis,
source and as_of per row override the flags. Empty cells are unknown values.
--basis defaults to official (ADR 0018). Imported data replaces the nutrition
data bundled with GoMnom for these ingredients and is never overwritten by it`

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
	rows, err := service.ParseNutritionCSV(f)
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
