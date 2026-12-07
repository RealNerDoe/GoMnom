// SPDX-License-Identifier: MPL-2.0

package main

import (
	"context"
	"fmt"

	"github.com/RealNerDoe/GoMnom/internal/config"
	"github.com/RealNerDoe/GoMnom/internal/netguard"
	"github.com/RealNerDoe/GoMnom/internal/notify"
	"github.com/RealNerDoe/GoMnom/internal/service"
)

// configureNotifications sets up Web Push (always: keys are generated on
// first start) and e-mail (when SMTP is configured).
func configureNotifications(ctx context.Context, cfg config.Config, svc *service.Service) error {
	private, public, err := svc.VAPIDKeys(ctx, cfg.VAPID.PrivateKey)
	if err != nil {
		return fmt.Errorf("vapid keys: %w", err)
	}
	// Endpoints come from browsers: only public https push services.
	guard := netguard.New(netguard.Options{UserAgent: "GoMnom push"})
	nc := service.NotifyConfig{
		Enabled:     cfg.NotificationsEnabled,
		UI:          cfg.UIEnabled,
		LinkBase:    linkBase(cfg),
		PublicURL:   publicURL(cfg),
		Push:        &notify.PushSender{PublicKey: public, PrivateKey: private, Subject: cfg.VAPID.Subject, HTTP: guard},
		VAPIDPublic: public,
	}
	if cfg.SMTP.Enabled() {
		nc.Mail = &notify.SMTPSender{Host: cfg.SMTP.Host, Port: cfg.SMTP.Port, Username: cfg.SMTP.Username, Password: cfg.SMTP.Password,
			From: *cfg.SMTP.From, TLS: cfg.SMTP.TLS}
	}
	svc.ConfigureNotifications(nc)
	return nil
}

// linkBase is where links in notifications point: this instance when it
// serves the PWA under a known URL, else an external frontend, else
// nowhere (no dead links in headless mode).
func linkBase(cfg config.Config) string {
	switch {
	case cfg.UIEnabled && cfg.PublicBaseURL != nil:
		return cfg.PublicBaseURL.String()
	case cfg.FrontendURL != nil:
		return cfg.FrontendURL.String()
	}
	return ""
}

func publicURL(cfg config.Config) string {
	if cfg.PublicBaseURL == nil {
		return ""
	}
	return cfg.PublicBaseURL.String()
}
