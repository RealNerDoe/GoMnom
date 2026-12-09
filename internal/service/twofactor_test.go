// SPDX-License-Identifier: MPL-2.0

package service

import (
	"encoding/base32"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// enableTOTP sets up and confirms TOTP for user and returns the secret.
func (e *cycleEnv) enableTOTP(user string) []byte {
	e.t.Helper()
	setup, err := e.svc.BeginTOTPSetup(e.ctx, e.session(user))
	if err != nil {
		e.t.Fatal(err)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup.Secret)
	if err != nil {
		e.t.Fatal(err)
	}
	code := auth.TOTPCode(secret, auth.TOTPStep(e.clock.Now()), auth.TOTPDigits)
	if _, err := e.svc.ConfirmTOTP(e.ctx, e.session(user), code); err != nil {
		e.t.Fatal(err)
	}
	e.clock.Set(e.clock.Now().Add(auth.TOTPPeriod))
	return secret
}

func TestTOTPSecretsAreSealedAndKeyChecked(t *testing.T) {
	e := newCycleEnv(t, 1, false)
	if _, err := e.svc.BeginTOTPSetup(e.ctx, e.session(e.members[0])); err == nil {
		t.Fatal("setup without configured key")
	}
	res, err := e.svc.ConfigureTwoFactor(e.ctx, Require2FAOff, "")
	if err != nil || !res.Generated || !res.FromDB {
		t.Fatalf("first start: %+v %v", res, err)
	}
	res, err = e.svc.ConfigureTwoFactor(e.ctx, Require2FAOff, "")
	if err != nil || res.Generated {
		t.Fatalf("second start must reuse the stored key: %+v %v", res, err)
	}
	secret := e.enableTOTP(e.members[0])
	row, err := storage.GetTOTP(e.ctx, e.db.R, e.members[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(row.Secret, base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)) || len(row.Secret) < 40 {
		t.Fatalf("secret stored in the clear: %q", row.Secret)
	}
	// Another key cannot read it: the startup check reports it.
	res, err = e.svc.ConfigureTwoFactor(e.ctx, Require2FAOff, auth.NewKey())
	if err != nil || res.Unreadable != 1 || res.FromDB {
		t.Fatalf("other key: %+v %v", res, err)
	}
	if _, err := e.svc.ConfigureTwoFactor(e.ctx, Require2FAOff, "too short"); err == nil {
		t.Fatal("invalid key accepted")
	}
}

func TestTOTPMailsResetAndExport(t *testing.T) {
	e := newCycleEnv(t, 1, false)
	_, mail := e.enableNotify("https://meals.example.org", true)
	if _, err := e.svc.ConfigureTwoFactor(e.ctx, Require2FAOff, ""); err != nil {
		t.Fatal(err)
	}
	owner := e.members[0]
	e.enableTOTP(owner)
	if mail.count() != 1 || !strings.Contains(mail.sent[0].mail.Subject, "Zwei-Faktor") || mail.sent[0].to != "owner@example.org" {
		t.Fatalf("mail on setup: %+v", mail.sent)
	}

	// The password alone now returns a challenge instead of a session.
	_, err := e.svc.PasswordLogin(e.ctx, "owner@example.org", "correct horse battery", "test")
	var ch *SecondFactorChallenge
	if !errors.As(err, &ch) || ch.Token == "" || strings.Join(ch.Factors, ",") != "totp,recovery" {
		t.Fatalf("password login with TOTP: %v", err)
	}

	export, err := e.svc.ExportMe(e.ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(export)
	if !strings.Contains(string(raw), `"authenticatorApp":[{"confirmed_at"`) || strings.Contains(string(raw), `"secret"`) {
		t.Fatalf("export: %s", raw)
	}

	found, err := e.svc.ResetTOTPByEmail(e.ctx, "Owner@Example.org")
	if err != nil || !found {
		t.Fatalf("reset: %v %v", found, err)
	}
	if mail.count() != 2 || !strings.Contains(mail.sent[1].mail.Text, "Betreiber") {
		t.Fatalf("mail on reset: %+v", mail.sent)
	}
	// The pending sign-in from before the reset is gone, too.
	if _, err := e.svc.FinishSecondFactor(e.ctx, RelyingParty{}, SecondFactorInput{Token: ch.Token, Method: FactorTOTP, Code: "123456"}); !errors.Is(err, ErrSecondFactorExpired) {
		t.Fatalf("pending sign-in after reset: %v", err)
	}
	if found, err := e.svc.ResetTOTPByEmail(e.ctx, "owner@example.org"); err != nil || found {
		t.Fatalf("second reset: %v %v", found, err)
	}
	if _, err := e.svc.ResetTOTPByEmail(e.ctx, "nobody@example.org"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("unknown account: %v", err)
	}
	ns, err := e.svc.PasswordLogin(e.ctx, "owner@example.org", "correct horse battery", "test")
	if err != nil || ns.Token == "" {
		t.Fatalf("password login after reset: %v", err)
	}
	var n int
	if err := e.db.R.QueryRow(`SELECT count(*) FROM audit_events WHERE action IN ('totp.enabled', 'totp.reset')`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("audit events: %d %v", n, err)
	}
}

func TestPendingLoginsArePurged(t *testing.T) {
	e := newCycleEnv(t, 1, false)
	if _, err := e.svc.ConfigureTwoFactor(e.ctx, Require2FAOff, ""); err != nil {
		t.Fatal(err)
	}
	e.enableTOTP(e.members[0])
	if _, err := e.svc.PasswordLogin(e.ctx, "owner@example.org", "correct horse battery", "test"); err == nil {
		t.Fatal("expected a challenge")
	}
	e.clock.Set(e.clock.Now().Add(PendingLoginTTL + time.Minute))
	if _, err := e.svc.PurgeExpired(e.ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.db.R.QueryRow(`SELECT count(*) FROM pending_logins`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("pending logins left: %d %v", n, err)
	}
}

func TestPendingLoginAllowsFiveAttempts(t *testing.T) {
	e := newCycleEnv(t, 1, false)
	if _, err := e.svc.ConfigureTwoFactor(e.ctx, Require2FAOff, ""); err != nil {
		t.Fatal(err)
	}
	secret := e.enableTOTP(e.members[0])
	_, err := e.svc.PasswordLogin(e.ctx, "owner@example.org", "correct horse battery", "test")
	var ch *SecondFactorChallenge
	if !errors.As(err, &ch) {
		t.Fatalf("challenge: %v", err)
	}
	for i := range 5 {
		if _, err := e.svc.FinishSecondFactor(e.ctx, RelyingParty{}, SecondFactorInput{Token: ch.Token, Method: FactorTOTP, Code: "000000"}); !errors.Is(err, ErrSecondFactorFailed) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	code := auth.TOTPCode(secret, auth.TOTPStep(e.clock.Now()), auth.TOTPDigits)
	if _, err := e.svc.FinishSecondFactor(e.ctx, RelyingParty{}, SecondFactorInput{Token: ch.Token, Method: FactorTOTP, Code: code}); !errors.Is(err, ErrSecondFactorExpired) {
		t.Fatalf("sixth attempt with the right code: %v", err)
	}
}

// Audit finding L2: changes to the sign-in are mailed to the person.
func TestSecurityMailsForSignInChanges(t *testing.T) {
	e := newCycleEnv(t, 1, false)
	_, mail := e.enableNotify("https://meals.example.org", true)
	owner := e.members[0]
	subjects := func() []string {
		mail.mu.Lock()
		defer mail.mu.Unlock()
		out := make([]string, len(mail.sent))
		for i, m := range mail.sent {
			out[i] = m.mail.Subject
		}
		return out
	}
	codes, err := e.svc.CreateRecoveryCodes(e.ctx, e.session(owner))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RecoveryLogin(e.ctx, "owner@example.org", codes[0], "test"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ChangePassword(e.ctx, owner, e.session(owner), "correct horse battery", "another long password"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetPasswordByEmail(e.ctx, "owner@example.org", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(subjects(), " | ")
	for _, want := range []string{"Neue Wiederherstellungscodes", "Anmeldung mit Wiederherstellungscode", "Passwort für GoMnom geändert", "Passwort für GoMnom zurückgesetzt"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing mail %q in %s", want, got)
		}
	}
}
