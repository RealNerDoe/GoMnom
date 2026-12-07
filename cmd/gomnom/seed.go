// SPDX-License-Identifier: MPL-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// cmdSeed adds the vegetarian starter recipes to a household.
func cmdSeed(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	householdID := fs.String("household", "", "household ID")
	if err := fs.Parse(args); err != nil || *householdID == "" {
		return errors.New("usage: gomnom seed --household <id>")
	}
	return withService(func(ctx context.Context, svc *service.Service) error {
		// The catalog may not be in the database yet if the server never ran.
		if err := svc.SyncCatalog(ctx); err != nil {
			return err
		}
		res, err := svc.SeedRecipesAsOperator(ctx, *householdID)
		if errors.Is(err, storage.ErrNotFound) {
			return fmt.Errorf("no household with ID %q", *householdID)
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "added %d starter recipes, %d already present\n", res.Created, res.Skipped)
		return nil
	})
}
