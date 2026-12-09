// SPDX-License-Identifier: MPL-2.0

package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/lock"
	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func cmdUser(args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: gomnom user create-owner|set-password|reset-2fa|list|disable|enable [flags]")
	}
	switch args[0] {
	case "list":
		return cmdUserList(stdout)
	case "disable", "enable":
		return cmdUserDisable(args[1:], stdout, args[0] == "disable")
	case "create-owner":
		return cmdCreateOwner(args[1:], stdin, stdout)
	case "set-password":
		return cmdSetPassword(args[1:], stdin, stdout)
	case "reset-2fa":
		return cmdResetTwoFactor(args[1:], stdout)
	default:
		return fmt.Errorf("unknown user command %q", args[0])
	}
}

// readPassword takes the password from stdin (--password-stdin, first line)
// or prompts twice on a terminal. Passwords are never accepted as flags,
// because flags end up in shell history and process listings.
func readPassword(fromStdin bool, stdin io.Reader, stdout io.Writer) (string, error) {
	if fromStdin {
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	f, ok := stdin.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return "", errors.New("no terminal: pass the password on stdin with --password-stdin")
	}
	fmt.Fprint(stdout, "Password: ")
	p1, err := term.ReadPassword(int(f.Fd()))
	fmt.Fprintln(stdout)
	if err != nil {
		return "", err
	}
	fmt.Fprint(stdout, "Repeat password: ")
	p2, err := term.ReadPassword(int(f.Fd()))
	fmt.Fprintln(stdout)
	if err != nil {
		return "", err
	}
	if string(p1) != string(p2) {
		return "", errors.New("passwords do not match")
	}
	return string(p1), nil
}

// withService opens the database for a user command. If no server runs, it
// takes the lock and migrates. While the server runs (docker compose exec),
// the server holds the lock; the command then works alongside it, which
// SQLite's own locking allows, provided the schema is current.
func withService(fn func(context.Context, *service.Service) error) error {
	cfg, _, err := loadConfig()
	if err != nil {
		return err
	}
	ctx := context.Background()
	svcFor := func(db *storage.DB) *service.Service {
		return service.New(db, auth.NewHasher(auth.DefaultArgon2, 1), service.DefaultOptions, nil, nil)
	}
	db, lk, err := openMigrated(ctx, cfg, newLogger(cfg, io.Discard))
	if err == nil {
		defer func() { _ = lk.Release() }()
		defer db.Close()
		return fn(ctx, svcFor(db))
	}
	if !errors.Is(err, lock.ErrHeld) {
		return err
	}
	db, err = storage.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	v, err := storage.SchemaVersion(ctx, db.R)
	if err != nil {
		return err
	}
	if v != storage.LatestVersion() {
		return fmt.Errorf("database schema %d differs from this binary (%d); use the same version as the running server", v, storage.LatestVersion())
	}
	return fn(ctx, svcFor(db))
}

func cmdCreateOwner(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("user create-owner", flag.ContinueOnError)
	email := fs.String("email", "", "e-mail address (sign-in name)")
	name := fs.String("name", "", "display name")
	householdName := fs.String("household", "", "name of the new household (default: \"<name>'s household\")")
	tz := fs.String("timezone", "", "IANA time zone of the household (default: GOMNOM_DEFAULT_TIMEZONE)")
	locale := fs.String("locale", "en", "language: de or en")
	pwStdin := fs.Bool("password-stdin", false, "read the password from the first line of stdin")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *email == "" || *name == "" {
		return errors.New("--email and --name are required")
	}
	cfg, _, err := loadConfig()
	if err != nil {
		return err
	}
	if *tz == "" {
		*tz = cfg.DefaultTimezone.String()
	}
	if *householdName == "" {
		*householdName = *name + "'s household"
	}
	password, err := readPassword(*pwStdin, stdin, stdout)
	if err != nil {
		return err
	}
	return withService(func(ctx context.Context, svc *service.Service) error {
		u, h, err := svc.CreateOwner(ctx, service.CreateOwnerInput{
			Email: *email, DisplayName: *name, Password: password, Locale: *locale,
			HouseholdName: *householdName, Timezone: *tz,
		})
		if err != nil {
			return describe(err)
		}
		fmt.Fprintf(stdout, "created owner %s (%s) of household %q (%s)\n", u.Email, u.ID, h.Name, h.ID)
		return nil
	})
}

func cmdSetPassword(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("user set-password", flag.ContinueOnError)
	email := fs.String("email", "", "e-mail address of the account")
	pwStdin := fs.Bool("password-stdin", false, "read the password from the first line of stdin")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *email == "" {
		return errors.New("--email is required")
	}
	password, err := readPassword(*pwStdin, stdin, stdout)
	if err != nil {
		return err
	}
	cfg, _, err := loadConfig()
	if err != nil {
		return err
	}
	return withService(func(ctx context.Context, svc *service.Service) error {
		configureCLIMail(cfg, svc)
		if err := svc.SetPasswordByEmail(ctx, *email, password); err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return fmt.Errorf("no account with e-mail %s", *email)
			}
			return describe(err)
		}
		fmt.Fprintf(stdout, "password of %s changed; all sessions were signed out\n", *email)
		return nil
	})
}

// describe turns validation errors into readable CLI messages.
func describe(err error) error {
	var v *service.ValidationError
	if errors.As(err, &v) {
		parts := make([]string, 0, len(v.Fields))
		for _, f := range v.Fields {
			parts = append(parts, strings.TrimPrefix(f.Field, "/")+": "+f.Message)
		}
		return errors.New(strings.Join(parts, "; "))
	}
	return err
}
