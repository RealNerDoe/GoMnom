// SPDX-License-Identifier: MPL-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func cmdUserList(stdout io.Writer) error {
	return withService(func(ctx context.Context, svc *service.Service) error {
		users, err := svc.OperatorUsers(ctx)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tE-MAIL\tNAME\tHOUSEHOLDS\tSTATE\tCREATED")
		for _, u := range users {
			state := "active"
			if u.Disabled {
				state = "disabled"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\t%s\n", u.ID, u.Email, u.DisplayName, u.Households, state, u.CreatedAt.Format(time.DateOnly))
		}
		return w.Flush()
	})
}

func cmdUserDisable(args []string, stdout io.Writer, disabled bool) error {
	name := "user enable"
	if disabled {
		name = "user disable"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	email := fs.String("email", "", "e-mail address of the account")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *email == "" {
		return errors.New("--email is required")
	}
	return withService(func(ctx context.Context, svc *service.Service) error {
		if err := svc.OperatorSetDisabled(ctx, *email, disabled); err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return fmt.Errorf("no account with e-mail %s", *email)
			}
			return describe(err)
		}
		if disabled {
			fmt.Fprintf(stdout, "%s disabled and signed out everywhere\n", *email)
		} else {
			fmt.Fprintf(stdout, "%s enabled\n", *email)
		}
		return nil
	})
}

func cmdHousehold(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: gomnom household list|delete [flags]")
	}
	switch args[0] {
	case "list":
		return withService(func(ctx context.Context, svc *service.Service) error {
			list, err := svc.OperatorHouseholds(ctx)
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tNAME\tMEMBERS\tRECIPES\tCREATED")
			for _, h := range list {
				fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%s\n", h.ID, h.Name, h.Members, h.Recipes, h.CreatedAt.Format(time.DateOnly))
			}
			return w.Flush()
		})
	case "delete":
		fs := flag.NewFlagSet("household delete", flag.ContinueOnError)
		id := fs.String("id", "", "household ID (see household list)")
		name := fs.String("name", "", "the household's exact name, as a safeguard")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *id == "" || *name == "" {
			return errors.New("--id and --name are required")
		}
		return withService(func(ctx context.Context, svc *service.Service) error {
			if err := svc.OperatorDeleteHousehold(ctx, *id, *name); err != nil {
				if errors.Is(err, storage.ErrNotFound) {
					return fmt.Errorf("no household %s", *id)
				}
				return describe(err)
			}
			fmt.Fprintf(stdout, "household %q deleted with all its data\n", *name)
			return nil
		})
	}
	return fmt.Errorf("unknown household command %q", args[0])
}
