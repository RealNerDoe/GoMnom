// SPDX-License-Identifier: MPL-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"

	"github.com/RealNerDoe/GoMnom/internal/config"
	"github.com/RealNerDoe/GoMnom/internal/notify"
	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// configureTwoFactor loads the TOTP key and reports setups it cannot
// read (ADR 0016).
func configureTwoFactor(ctx context.Context, cfg config.Config, svc *service.Service, logger *slog.Logger) error {
	res, err := svc.ConfigureTwoFactor(ctx, cfg.Require2FA, cfg.TOTPKey)
	if err != nil {
		return fmt.Errorf("two-factor authentication: %w", err)
	}
	if res.Generated {
		logger.Info("generated a key for TOTP secrets and stored it in the database; set GOMNOM_TOTP_KEY_FILE to keep it apart from backups")
	}
	if res.Unreadable > 0 {
		logger.Error("TOTP setups cannot be decrypted with the current key; affected people sign in with a passkey or a recovery code and set up TOTP again",
			slog.Int("count", res.Unreadable))
	}
	if cfg.Require2FA != service.Require2FAOff {
		logger.Info("second factor required", slog.String("for", cfg.Require2FA))
	}
	return nil
}

// configureCLIMail lets operator commands send security e-mails to the
// person concerned, if SMTP is set up.
func configureCLIMail(cfg config.Config, svc *service.Service) {
	if cfg.SMTP.Enabled() {
		svc.ConfigureNotifications(service.NotifyConfig{Enabled: true, Mail: &notify.SMTPSender{Host: cfg.SMTP.Host, Port: cfg.SMTP.Port,
			Username: cfg.SMTP.Username, Password: cfg.SMTP.Password, From: *cfg.SMTP.From, TLS: cfg.SMTP.TLS}})
	}
}

// cmdResetTwoFactor removes the authenticator app of an account whose
// owner lost it. Only operators can do this, through the CLI.
func cmdResetTwoFactor(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("user reset-2fa", flag.ContinueOnError)
	email := fs.String("email", "", "e-mail address of the account")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *email == "" {
		return errors.New("--email is required")
	}
	cfg, _, err := loadConfig()
	if err != nil {
		return err
	}
	return withService(func(ctx context.Context, svc *service.Service) error {
		configureCLIMail(cfg, svc)
		found, err := svc.ResetTOTPByEmail(ctx, *email)
		if errors.Is(err, storage.ErrNotFound) {
			return fmt.Errorf("no account with e-mail %s", *email)
		}
		if err != nil {
			return describe(err)
		}
		if !found {
			fmt.Fprintf(stdout, "%s has no authenticator app set up; nothing changed\n", *email)
			return nil
		}
		fmt.Fprintf(stdout, "authenticator app of %s removed; the person can sign in with the password and set it up again\n", *email)
		return nil
	})
}
