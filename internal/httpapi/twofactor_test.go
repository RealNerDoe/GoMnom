// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"encoding/base32"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/service"
)

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newClockEnv(t *testing.T) (*env, *testClock) {
	clock := &testClock{t: time.Now().UTC()}
	return newEnvAt(t, clock.now), clock
}

// setupTOTP sets up an authenticator app for the signed-in client and
// returns the secret and the recovery codes shown on confirmation.
func setupTOTP(t *testing.T, c *client, clock *testClock) ([]byte, []string) {
	t.Helper()
	rr := c.do("POST", "/api/v1/me/totp", nil, nil)
	if rr.Code != 201 {
		t.Fatalf("begin setup: %d %s", rr.Code, rr.Body)
	}
	var setup TOTPSetup
	_ = json.Unmarshal(rr.Body.Bytes(), &setup)
	if !strings.HasPrefix(setup.Uri, "otpauth://totp/GoMnom:") || !strings.HasPrefix(setup.QrCodeSvg, "<svg") || rr.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("setup = %+v", setup)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup.Secret)
	if err != nil {
		t.Fatal(err)
	}
	if rr := c.do("POST", "/api/v1/me/totp/confirm", map[string]string{"code": "000000"}, nil); rr.Code != 422 {
		t.Fatalf("wrong confirmation code: %d", rr.Code)
	}
	rr = c.do("POST", "/api/v1/me/totp/confirm", map[string]string{"code": totpNow(secret, clock)}, nil)
	if rr.Code != 200 {
		t.Fatalf("confirm: %d %s", rr.Code, rr.Body)
	}
	var confirmed TOTPConfirmed
	_ = json.Unmarshal(rr.Body.Bytes(), &confirmed)
	var codes []string
	if confirmed.RecoveryCodes != nil {
		codes = *confirmed.RecoveryCodes
	}
	// Codes are bound to a time step; move on so the next one is new.
	clock.advance(auth.TOTPPeriod)
	return secret, codes
}

func totpNow(secret []byte, clock *testClock) string {
	return auth.TOTPCode(secret, auth.TOTPStep(clock.now()), auth.TOTPDigits)
}

// startLogin sends the password and returns the pending sign-in.
func startLogin(t *testing.T, c *client, email string) SecondFactorChallenge {
	t.Helper()
	rr := c.login(email, testPassword)
	p := decodeProblem(t, rr)
	if rr.Code != 401 || p.Type != ProblemTypePrefix+ProblemSecondFactorRequired || p.SecondFactor == nil || p.SecondFactor.Token == "" {
		t.Fatalf("password step: %d %s", rr.Code, rr.Body)
	}
	if c.cookie != nil {
		t.Fatal("cookie set before the second factor")
	}
	return *p.SecondFactor
}

func finishLogin(c *client, body map[string]any) *httptest.ResponseRecorder {
	rr := c.do("POST", "/api/v1/auth/second-factor", body, nil)
	if rr.Code == 200 {
		var me Me
		_ = json.Unmarshal(rr.Body.Bytes(), &me)
		c.csrf = me.CsrfToken
	}
	return rr
}

func TestTOTPSetupAndTwoStepLogin(t *testing.T) {
	e, clock := newClockEnv(t)
	e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")

	var me Me
	_ = json.Unmarshal(c.do("GET", "/api/v1/me", nil, nil).Body.Bytes(), &me)
	if me.TotpEnabled || me.SecondFactorSetupRequired {
		t.Fatalf("me before setup = %+v", me)
	}
	secret, codes := setupTOTP(t, c, clock)
	if len(codes) != service.RecoveryCodeCount {
		t.Fatalf("recovery codes on first setup: %v", codes)
	}
	_ = json.Unmarshal(c.do("GET", "/api/v1/me", nil, nil).Body.Bytes(), &me)
	if !me.TotpEnabled {
		t.Fatal("totpEnabled not set")
	}
	if rr := c.do("POST", "/api/v1/me/totp", nil, nil); rr.Code != 409 {
		t.Fatalf("second setup while active: %d", rr.Code)
	}

	// A wrong password looks the same as without 2FA.
	other := e.client()
	if rr := other.login("anna@example.org", "wrong password!"); rr.Code != 401 || problemType(t, rr) != ProblemInvalidCredentials || strings.Contains(rr.Body.String(), "secondFactor") {
		t.Fatalf("wrong password: %d %s", rr.Code, rr.Body)
	}
	ch := startLogin(t, other, "anna@example.org")
	if strings.Join(toStrings(ch.Factors), ",") != "totp,recovery" {
		t.Fatalf("factors = %v", ch.Factors)
	}
	if rr := finishLogin(other, map[string]any{"token": ch.Token, "method": "totp", "code": "000000"}); rr.Code != 401 || problemType(t, rr) != ProblemSecondFactorFailed {
		t.Fatalf("wrong code: %d %s", rr.Code, rr.Body)
	}
	code := totpNow(secret, clock)
	if rr := finishLogin(other, map[string]any{"token": ch.Token, "method": "totp", "code": code}); rr.Code != 200 || other.cookie == nil {
		t.Fatalf("second factor: %d %s", rr.Code, rr.Body)
	}
	if rr := other.do("GET", "/api/v1/households", nil, nil); rr.Code != 200 {
		t.Fatalf("session after 2FA: %d", rr.Code)
	}
	// The pending sign-in is used up, and the same code is never accepted twice.
	if rr := finishLogin(e.client(), map[string]any{"token": ch.Token, "method": "totp", "code": code}); rr.Code != 401 || problemType(t, rr) != ProblemSecondFactorExpired {
		t.Fatalf("pending sign-in reused: %d", rr.Code)
	}
	third := e.client()
	ch = startLogin(t, third, "anna@example.org")
	if rr := finishLogin(third, map[string]any{"token": ch.Token, "method": "totp", "code": code}); rr.Code != 401 {
		t.Fatalf("replayed code: %d", rr.Code)
	}
	// A recovery code works once as second factor.
	if rr := finishLogin(third, map[string]any{"token": ch.Token, "method": "recovery", "code": codes[0]}); rr.Code != 200 {
		t.Fatalf("recovery code as second factor: %d %s", rr.Code, rr.Body)
	}
	fourth := e.client()
	ch = startLogin(t, fourth, "anna@example.org")
	if rr := finishLogin(fourth, map[string]any{"token": ch.Token, "method": "recovery", "code": codes[0]}); rr.Code != 401 {
		t.Fatalf("used recovery code: %d", rr.Code)
	}

	// Removing needs a recent sign-in, then the password alone is enough again.
	clock.advance(time.Hour)
	if rr := c.do("DELETE", "/api/v1/me/totp", nil, nil); rr.Code != 403 || problemType(t, rr) != ProblemReauthRequired {
		t.Fatalf("remove without recent sign-in: %d", rr.Code)
	}
	if rr := c.do("POST", "/api/v1/auth/reauthenticate", map[string]string{"password": testPassword}, nil); rr.Code != 422 || !strings.Contains(rr.Body.String(), "/code") {
		t.Fatalf("reauthenticate without code: %d %s", rr.Code, rr.Body)
	}
	if rr := c.do("POST", "/api/v1/auth/reauthenticate", map[string]string{"password": testPassword, "code": totpNow(secret, clock)}, nil); rr.Code != 204 {
		t.Fatalf("reauthenticate with code: %d %s", rr.Code, rr.Body)
	}
	if rr := c.do("DELETE", "/api/v1/me/totp", nil, nil); rr.Code != 204 {
		t.Fatalf("remove: %d", rr.Code)
	}
	if rr := e.client().login("anna@example.org", testPassword); rr.Code != 200 {
		t.Fatalf("password login after removal: %d", rr.Code)
	}
	// A second setup keeps the existing recovery codes.
	if _, codes := setupTOTP(t, c, clock); codes != nil {
		t.Fatalf("recovery codes replaced on second setup: %v", codes)
	}
}

func toStrings(fs []SecondFactorChallengeFactors) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = string(f)
	}
	return out
}

func TestSecondFactorAttemptsAndExpiry(t *testing.T) {
	e, clock := newClockEnv(t)
	e.owner("anna@example.org")
	secret, _ := setupTOTP(t, e.signedIn("anna@example.org"), clock)

	c := e.client()
	ch := startLogin(t, c, "anna@example.org")
	// The password counted as the first of five attempts per account; four
	// wrong codes use up the rest (the pending sign-in itself allows five,
	// see the service tests).
	for i := range 4 {
		if rr := finishLogin(c, map[string]any{"token": ch.Token, "method": "totp", "code": "000000"}); rr.Code != 401 {
			t.Fatalf("attempt %d: %d", i, rr.Code)
		}
	}
	// Even the right code is refused now; the account is rate limited
	// like after wrong passwords.
	rr := finishLogin(c, map[string]any{"token": ch.Token, "method": "totp", "code": totpNow(secret, clock)})
	if rr.Code != 429 && (rr.Code != 401 || problemType(t, rr) != ProblemSecondFactorExpired) {
		t.Fatalf("after five attempts: %d %s", rr.Code, rr.Body)
	}
	if rr := e.client().login("anna@example.org", testPassword); rr.Code != 429 {
		t.Fatalf("password sign-in after failed codes: %d", rr.Code)
	}

	// Pending sign-ins expire after five minutes.
	e2, clock2 := newClockEnv(t)
	e2.owner("bob@example.org")
	secret2, _ := setupTOTP(t, e2.signedIn("bob@example.org"), clock2)
	c2 := e2.client()
	ch = startLogin(t, c2, "bob@example.org")
	clock2.advance(service.PendingLoginTTL + time.Second)
	if rr := finishLogin(c2, map[string]any{"token": ch.Token, "method": "totp", "code": totpNow(secret2, clock2)}); rr.Code != 401 || problemType(t, rr) != ProblemSecondFactorExpired {
		t.Fatalf("expired pending sign-in: %d %s", rr.Code, rr.Body)
	}
	if rr := finishLogin(c2, map[string]any{"token": "nonsense", "method": "totp", "code": "123456"}); rr.Code != 401 || problemType(t, rr) != ProblemSecondFactorExpired {
		t.Fatalf("unknown token: %d", rr.Code)
	}
}

func TestPasskeyAsSecondFactor(t *testing.T) {
	e, clock := newClockEnv(t)
	e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	a := newSoftAuthenticator(t)
	registerPasskey(t, c, a, "Phone")
	setupTOTP(t, c, clock)

	other := e.client()
	ch := startLogin(t, other, "anna@example.org")
	if strings.Join(toStrings(ch.Factors), ",") != "totp,passkey,recovery" {
		t.Fatalf("factors = %v", ch.Factors)
	}
	rr := other.do("POST", "/api/v1/auth/second-factor/passkey-options", map[string]string{"token": ch.Token}, nil)
	if rr.Code != 200 {
		t.Fatalf("passkey options: %d %s", rr.Code, rr.Body)
	}
	id, opts := decodeCeremony(t, rr.Body.Bytes())
	if allowed, _ := opts["allowCredentials"].([]any); len(allowed) != 1 {
		t.Fatalf("allowCredentials = %v", opts["allowCredentials"])
	}
	// A foreign authenticator is refused.
	if rr := finishLogin(other, map[string]any{"token": ch.Token, "method": "passkey", "ceremonyId": id,
		"credential": newSoftAuthenticator(t).get(opts, "http://localhost")}); rr.Code != 401 {
		t.Fatalf("foreign passkey: %d", rr.Code)
	}
	rr = other.do("POST", "/api/v1/auth/second-factor/passkey-options", map[string]string{"token": ch.Token}, nil)
	id, opts = decodeCeremony(t, rr.Body.Bytes())
	if rr := finishLogin(other, map[string]any{"token": ch.Token, "method": "passkey", "ceremonyId": id,
		"credential": a.get(opts, "http://localhost")}); rr.Code != 200 {
		t.Fatalf("passkey as second factor: %d %s", rr.Code, rr.Body)
	}
	// The passkey sign-in itself never asks for a second factor.
	if code := passkeyLogin(t, e.client(), a, "http://localhost"); code != 200 {
		t.Fatalf("passkey sign-in: %d", code)
	}
}

func TestSecondFactorRequirement(t *testing.T) {
	e, clock := newClockEnv(t)
	_, h := e.owner("anna@example.org")
	bob := e.join(h.ID, "bob@example.org", household.RoleMember)
	anna := e.signedIn("anna@example.org")
	member := e.signedIn("bob@example.org")
	if _, err := e.svc.ConfigureTwoFactor(context.Background(), service.Require2FAManagers, ""); err != nil {
		t.Fatal(err)
	}

	// Running sessions are affected at once.
	var me Me
	_ = json.Unmarshal(anna.do("GET", "/api/v1/me", nil, nil).Body.Bytes(), &me)
	if !me.SecondFactorSetupRequired {
		t.Fatal("owner without TOTP not flagged")
	}
	if rr := anna.do("GET", "/api/v1/households/"+h.ID, nil, nil); rr.Code != 403 || problemType(t, rr) != ProblemSecondFactorSetupRequired {
		t.Fatalf("household read before setup: %d %s", rr.Code, rr.Body)
	}
	if rr := anna.do("PATCH", "/api/v1/me", map[string]string{"displayName": "A"}, nil); rr.Code != 403 {
		t.Fatalf("account change before setup: %d", rr.Code)
	}
	if rr := anna.do("GET", "/api/v1/me/totp", nil, nil); rr.Code != 200 || !strings.Contains(rr.Body.String(), `"required":true`) {
		t.Fatalf("totp status: %d %s", rr.Code, rr.Body)
	}
	// Members are not affected in "managers" mode.
	if rr := member.do("GET", "/api/v1/households/"+h.ID, nil, nil); rr.Code != 200 {
		t.Fatalf("member: %d", rr.Code)
	}
	setupTOTP(t, anna, clock)
	if rr := anna.do("GET", "/api/v1/households/"+h.ID, nil, nil); rr.Code != 200 {
		t.Fatalf("after setup: %d %s", rr.Code, rr.Body)
	}

	// "all" includes members; an account without a password meets it.
	if _, err := e.svc.ConfigureTwoFactor(context.Background(), service.Require2FAAll, ""); err != nil {
		t.Fatal(err)
	}
	if rr := member.do("GET", "/api/v1/households/"+h.ID, nil, nil); rr.Code != 403 {
		t.Fatalf("member in mode all: %d", rr.Code)
	}
	if _, err := e.db.W.Exec(`DELETE FROM password_credentials WHERE user_id = ?`, bob.ID); err != nil {
		t.Fatal(err)
	}
	if rr := member.do("GET", "/api/v1/households/"+h.ID, nil, nil); rr.Code != 200 {
		t.Fatalf("account without password: %d", rr.Code)
	}
	if rr := member.do("POST", "/api/v1/auth/logout", nil, nil); rr.Code != 204 {
		t.Fatalf("logout: %d", rr.Code)
	}
}

// TestConcurrentAttemptsAreLimited is the regression test for the audit
// finding M1: attempts are counted before the check, so concurrent wrong
// passwords or codes cannot all reach it.
func TestConcurrentAttemptsAreLimited(t *testing.T) {
	e, clock := newClockEnv(t)
	e.owner("anna@example.org")
	setupTOTP(t, e.signedIn("anna@example.org"), clock)

	count := func(n int, attempt func(i int) int) map[int]int {
		var mu sync.Mutex
		var wg sync.WaitGroup
		codes := map[int]int{}
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c := attempt(i)
				mu.Lock()
				codes[c]++
				mu.Unlock()
			}()
		}
		wg.Wait()
		return codes
	}
	// One pending sign-in, then 50 concurrent wrong codes.
	ch := startLogin(t, e.client(), "anna@example.org")
	codes := count(50, func(int) int {
		return finishLogin(e.client(), map[string]any{"token": ch.Token, "method": "totp", "code": "000000"}).Code
	})
	if codes[401] > 5 || codes[401]+codes[429] != 50 {
		t.Fatalf("parallel wrong codes: %v", codes)
	}

	wrong := count(50, func(int) int {
		c := e.client()
		return c.do("POST", "/api/v1/auth/password-login", map[string]string{"email": "anna@example.org", "password": "wrong password!"}, nil).Code
	})
	if wrong[401] > 5 || wrong[401]+wrong[429] != 50 {
		t.Fatalf("parallel wrong passwords: %v", wrong)
	}
}
