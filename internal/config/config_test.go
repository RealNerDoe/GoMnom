// SPDX-License-Identifier: MPL-2.0

package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func lookupMap(m map[string]string) LookupFunc {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func environOf(m map[string]string) []string {
	var out []string
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}

func noEnvFile(t *testing.T, m map[string]string) map[string]string {
	t.Helper()
	if _, ok := m["GOMNOM_ENV_FILE"]; !ok {
		// Point at an empty file so a developer's local .env never leaks into tests.
		p := filepath.Join(t.TempDir(), "empty.env")
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		m["GOMNOM_ENV_FILE"] = p
	}
	return m
}

func TestDefaults(t *testing.T) {
	env := noEnvFile(t, map[string]string{})
	res, err := Load(lookupMap(env), environOf(env))
	if err != nil {
		t.Fatal(err)
	}
	c := res.Config
	if c.ListenAddr != ":8080" || !c.UIEnabled || c.DBPath != "data/gomnom.db" {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if c.BackupDir != filepath.Join("data", "backups") {
		t.Fatalf("backup dir default = %q", c.BackupDir)
	}
	if c.DefaultTimezone.String() != "Europe/Berlin" || c.AIMode != AIModeExternalAgent {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if c.ShutdownTimeout != 20*time.Second || c.MetricsListenAddr != "" || c.PublicBaseURL != nil {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if c.URLImport.Burst != 30 || c.URLImport.Interval != 10*time.Second || !c.MCPHTTPEnabled {
		t.Fatalf("unexpected defaults: %+v", c.URLImport)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", res.Warnings)
	}
}

func TestURLImportRate(t *testing.T) {
	env := noEnvFile(t, map[string]string{"GOMNOM_URL_IMPORT_BURST": "100", "GOMNOM_URL_IMPORT_INTERVAL": "2s"})
	res, err := Load(lookupMap(env), environOf(env))
	if err != nil || res.Config.URLImport.Burst != 100 || res.Config.URLImport.Interval != 2*time.Second {
		t.Fatalf("custom rate: %+v %v", res.Config.URLImport, err)
	}
	for k, v := range map[string]string{"GOMNOM_URL_IMPORT_BURST": "0", "GOMNOM_URL_IMPORT_INTERVAL": "-1s"} {
		env := noEnvFile(t, map[string]string{k: v})
		if _, err := Load(lookupMap(env), environOf(env)); err == nil || !strings.Contains(err.Error(), strings.TrimPrefix(k, "GOMNOM_")) {
			t.Errorf("%s=%s accepted: %v", k, v, err)
		}
	}
}

func TestProcessEnvOverridesDotenv(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	content := "# comment\nGOMNOM_UI_ENABLED=false\nexport GOMNOM_LOG_LEVEL=debug\nGOMNOM_DB_PATH=\"/srv/a b.db\"\n"
	if err := os.WriteFile(envFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"GOMNOM_ENV_FILE": envFile, "GOMNOM_LOG_LEVEL": "warn"}
	res, err := Load(lookupMap(env), environOf(env))
	if err != nil {
		t.Fatal(err)
	}
	c := res.Config
	if c.UIEnabled {
		t.Error("UI_ENABLED from .env not applied")
	}
	if c.LogLevel != "warn" {
		t.Errorf("process env must win, got %q", c.LogLevel)
	}
	if c.DBPath != "/srv/a b.db" {
		t.Errorf("quoted value not parsed: %q", c.DBPath)
	}
}

func TestExplicitMissingEnvFileFails(t *testing.T) {
	env := map[string]string{"GOMNOM_ENV_FILE": filepath.Join(t.TempDir(), "missing.env")}
	if _, err := Load(lookupMap(env), nil); err == nil {
		t.Fatal("expected error for missing explicit env file")
	}
}

func TestFileSecrets(t *testing.T) {
	p := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(p, []byte("https://meals.example.org/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := noEnvFile(t, map[string]string{"GOMNOM_PUBLIC_BASE_URL_FILE": p})
	res, err := Load(lookupMap(env), environOf(env))
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Config.PublicBaseURL.String(); got != "https://meals.example.org" {
		t.Fatalf("PublicBaseURL = %q", got)
	}

	env["GOMNOM_PUBLIC_BASE_URL"] = "https://other.example.org"
	if _, err := Load(lookupMap(env), nil); err == nil {
		t.Fatal("value and _FILE together must fail")
	}
}

func TestValidationErrorsAreCollected(t *testing.T) {
	env := noEnvFile(t, map[string]string{
		"GOMNOM_UI_ENABLED":       "maybe",
		"GOMNOM_LISTEN_ADDR":      "8080",
		"GOMNOM_DEFAULT_TIMEZONE": "Mars/Olympus",
		"GOMNOM_AI_MODE":          "magic",
		"GOMNOM_PUBLIC_BASE_URL":  "ftp://x",
		"GOMNOM_TRUSTED_PROXIES":  "10.0.0.0/8, nonsense",
		"GOMNOM_SHUTDOWN_TIMEOUT": "-1s",
		"GOMNOM_DB_PATH":          ":memory:",
	})
	_, err := Load(lookupMap(env), nil)
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"UI_ENABLED", "LISTEN_ADDR", "DEFAULT_TIMEZONE", "AI_MODE", "PUBLIC_BASE_URL", "TRUSTED_PROXIES", "SHUTDOWN_TIMEOUT", "DB_PATH"} {
		if !strings.Contains(err.Error(), "GOMNOM_"+want) {
			t.Errorf("error does not mention %s: %v", want, err)
		}
	}
}

func TestTrustedProxiesAndMetrics(t *testing.T) {
	env := noEnvFile(t, map[string]string{
		"GOMNOM_TRUSTED_PROXIES":     "172.18.0.0/16, 10.1.2.3, ::1",
		"GOMNOM_METRICS_LISTEN_ADDR": ":9090",
	})
	res, err := Load(lookupMap(env), environOf(env))
	if err != nil {
		t.Fatal(err)
	}
	got := res.Config.TrustedProxies
	if len(got) != 3 || got[0].String() != "172.18.0.0/16" || got[1].String() != "10.1.2.3/32" || got[2].String() != "::1/128" {
		t.Fatalf("TrustedProxies = %v", got)
	}

	env["GOMNOM_METRICS_LISTEN_ADDR"] = ":8080"
	if _, err := Load(lookupMap(env), nil); err == nil {
		t.Fatal("metrics address equal to listen address must fail")
	}
}

func TestUnknownKeysWarn(t *testing.T) {
	// The Compose keys share the .env with the container and stay quiet.
	env := noEnvFile(t, map[string]string{"GOMNOM_UI_ENABLE": "true", "OTHER": "x", "GOMNOM_LOG_LEVEL_FILE": "",
		"GOMNOM_IMAGE": "nerdoe/gomnom:1", "GOMNOM_DOMAIN": "meals.example.org", "GOMNOM_HOST_PORT": "8095", "GOMNOM_UID": "1000", "GOMNOM_GID": "1000"})
	res, err := Load(lookupMap(env), environOf(env))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "GOMNOM_UI_ENABLE") {
		t.Fatalf("warnings = %v", res.Warnings)
	}
}

func TestParseDotenv(t *testing.T) {
	in := "A=1\nB = two # trailing\nC=\"x\\ny\\\"z\"\nD='$NOT_EXPANDED'\n\n#E=5\n"
	got, err := parseDotenv(bufio.NewScanner(strings.NewReader(in)))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "1", "B": "two", "C": "x\ny\"z", "D": "$NOT_EXPANDED"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if _, ok := got["E"]; ok {
		t.Error("commented key parsed")
	}
	if _, err := parseDotenv(bufio.NewScanner(strings.NewReader("no equals sign\n"))); err == nil {
		t.Error("expected parse error")
	}
}

func TestOIDC(t *testing.T) {
	env := noEnvFile(t, map[string]string{})
	res, err := Load(lookupMap(env), nil)
	if err != nil || res.Config.OIDC.Enabled() {
		t.Fatalf("OIDC must be off by default: %+v %v", res.Config.OIDC, err)
	}

	env = noEnvFile(t, map[string]string{
		"GOMNOM_OIDC_ISSUER_URL":    "https://id.example.org/",
		"GOMNOM_OIDC_CLIENT_ID":     "gomnom",
		"GOMNOM_OIDC_CLIENT_SECRET": "s3cret",
		"GOMNOM_OIDC_DISPLAY_NAME":  "Pocket ID",
		"GOMNOM_OIDC_SCOPES":        "email profile groups",
	})
	res, err = Load(lookupMap(env), environOf(env))
	if err != nil {
		t.Fatal(err)
	}
	o := res.Config.OIDC
	if !o.Enabled() || o.IssuerURL != "https://id.example.org" || o.ClientSecret != "s3cret" || o.DisplayName != "Pocket ID" ||
		strings.Join(o.Scopes, " ") != "openid email profile groups" {
		t.Fatalf("oidc = %+v", o)
	}

	for _, bad := range []map[string]string{
		{"GOMNOM_OIDC_ISSUER_URL": "http://id.example.org", "GOMNOM_OIDC_CLIENT_ID": "x"},
		{"GOMNOM_OIDC_ISSUER_URL": "https://id.example.org"},
	} {
		if _, err := Load(lookupMap(noEnvFile(t, bad)), nil); err == nil {
			t.Errorf("expected error for %v", bad)
		}
	}
	local := noEnvFile(t, map[string]string{"GOMNOM_OIDC_ISSUER_URL": "http://localhost:9999", "GOMNOM_OIDC_CLIENT_ID": "x"})
	if _, err := Load(lookupMap(local), nil); err != nil {
		t.Errorf("http issuer on localhost must be allowed for tests: %v", err)
	}
}

func TestAIProvider(t *testing.T) {
	res, err := Load(lookupMap(noEnvFile(t, map[string]string{})), nil)
	if err != nil || res.Config.AIMode != AIModeExternalAgent || res.Config.AI.Timeout != 90*time.Second || res.Config.AI.MaxRetries != 2 {
		t.Fatalf("defaults: %+v %v", res.Config.AI, err)
	}

	// A local OpenAI-compatible server needs no key.
	env := noEnvFile(t, map[string]string{"GOMNOM_AI_MODE": "internal_provider", "GOMNOM_AI_BASE_URL": "http://ollama:11434/v1/",
		"GOMNOM_AI_MODEL": "llama3.3", "GOMNOM_AI_PRICE_INPUT_CENTS": "0"})
	res, err = Load(lookupMap(env), environOf(env))
	if err != nil || res.Config.AI.BaseURL != "http://ollama:11434/v1" || res.Config.AI.Model != "llama3.3" || len(res.Warnings) != 0 {
		t.Fatalf("ollama: %+v %v %v", res.Config.AI, err, res.Warnings)
	}
	env = noEnvFile(t, map[string]string{"GOMNOM_AI_MODE": "internal_provider", "GOMNOM_AI_PROVIDER": "anthropic", "GOMNOM_AI_API_KEY": "sk-x",
		"GOMNOM_AI_PRICE_INPUT_CENTS": "400", "GOMNOM_AI_PRICE_OUTPUT_CENTS": "2000"})
	if res, err = Load(lookupMap(env), nil); err != nil || res.Config.AI.Model != DefaultAnthropicModel || res.Config.AI.PriceOutputCents != 2000 {
		t.Fatalf("anthropic: %+v %v", res.Config.AI, err)
	}

	for name, bad := range map[string]map[string]string{
		"MODEL":          {"GOMNOM_AI_MODE": "internal_provider", "GOMNOM_AI_BASE_URL": "http://ollama:11434/v1"},
		"API_KEY":        {"GOMNOM_AI_MODE": "internal_provider", "GOMNOM_AI_PROVIDER": "anthropic"},
		"AI_BASE_URL":    {"GOMNOM_AI_BASE_URL": "ftp://x"},
		"AI_PROVIDER":    {"GOMNOM_AI_PROVIDER": "magic"},
		"AI_MAX_RETRIES": {"GOMNOM_AI_MAX_RETRIES": "-1"},
	} {
		if _, err := Load(lookupMap(noEnvFile(t, bad)), nil); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNotificationConfig(t *testing.T) {
	env := noEnvFile(t, map[string]string{"GOMNOM_SMTP_HOST": "mail.example.org", "GOMNOM_SMTP_FROM": "GoMnom <gomnom@example.org>",
		"GOMNOM_SMTP_PORT": "465", "GOMNOM_SMTP_TLS": "tls"})
	res, err := Load(lookupMap(env), environOf(env))
	if err != nil || !res.Config.SMTP.Enabled() || res.Config.SMTP.From.Address != "gomnom@example.org" || res.Config.SMTP.Port != 465 ||
		res.Config.VAPID.Subject != "mailto:gomnom@example.org" || len(res.Warnings) != 0 {
		t.Fatalf("smtp: %+v %+v %v %v", res.Config.SMTP, res.Config.VAPID, err, res.Warnings)
	}
	env = noEnvFile(t, map[string]string{"GOMNOM_PUBLIC_BASE_URL": "https://meals.example.org", "GOMNOM_FRONTEND_URL": "https://app.example.org/"})
	if res, err = Load(lookupMap(env), nil); err != nil || res.Config.SMTP.Enabled() || res.Config.VAPID.Subject != "https://meals.example.org" ||
		res.Config.FrontendURL.String() != "https://app.example.org" {
		t.Fatalf("defaults: %+v %v", res.Config, err)
	}
	for name, bad := range map[string]map[string]string{
		"SMTP_FROM":     {"GOMNOM_SMTP_HOST": "mail.example.org"},
		"SMTP_TLS":      {"GOMNOM_SMTP_HOST": "mail.example.org", "GOMNOM_SMTP_FROM": "a@example.org", "GOMNOM_SMTP_TLS": "maybe"},
		"VAPID_SUBJECT": {"GOMNOM_VAPID_SUBJECT": "ops@example.org"},
	} {
		if _, err := Load(lookupMap(noEnvFile(t, bad)), nil); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSMTPPortAndTLSWarn(t *testing.T) {
	for _, c := range []struct {
		port, tls string
		warn      bool
	}{{"465", "", true}, {"465", "tls", false}, {"587", "tls", true}, {"587", "starttls", false}, {"2525", "starttls", false}} {
		env := noEnvFile(t, map[string]string{"GOMNOM_SMTP_HOST": "smtp.example.org", "GOMNOM_SMTP_PORT": c.port, "GOMNOM_SMTP_FROM": "GoMnom <a@example.org>",
			"GOMNOM_PUBLIC_BASE_URL": "https://meals.example.org"})
		if c.tls != "" {
			env["GOMNOM_SMTP_TLS"] = c.tls
		}
		res, err := Load(lookupMap(env), environOf(env))
		if err != nil {
			t.Fatalf("%s/%s: %v", c.port, c.tls, err)
		}
		got := strings.Contains(strings.Join(res.Warnings, "\n"), "GOMNOM_SMTP_TLS")
		if got != c.warn {
			t.Errorf("port %s tls %q: warning %v, want %v (%v)", c.port, c.tls, got, c.warn, res.Warnings)
		}
	}
}

func TestTwoFactorConfig(t *testing.T) {
	res, err := Load(lookupMap(noEnvFile(t, map[string]string{})), nil)
	if err != nil || res.Config.Require2FA != "off" || res.Config.TOTPKey != "" {
		t.Fatalf("defaults: %q %q %v", res.Config.Require2FA, res.Config.TOTPKey, err)
	}
	keyFile := filepath.Join(t.TempDir(), "totp.key")
	if err := os.WriteFile(keyFile, []byte(strings.Repeat("ab", 32)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := noEnvFile(t, map[string]string{"GOMNOM_REQUIRE_2FA": "managers", "GOMNOM_TOTP_KEY_FILE": keyFile})
	res, err = Load(lookupMap(env), environOf(env))
	if err != nil || res.Config.Require2FA != "managers" || res.Config.TOTPKey != strings.Repeat("ab", 32) || len(res.Warnings) != 0 {
		t.Fatalf("configured: %q %q %v %v", res.Config.Require2FA, res.Config.TOTPKey, err, res.Warnings)
	}
	for name, bad := range map[string]map[string]string{
		"REQUIRE_2FA": {"GOMNOM_REQUIRE_2FA": "admins"},
		"TOTP_KEY":    {"GOMNOM_TOTP_KEY": "too short"},
	} {
		if _, err := Load(lookupMap(noEnvFile(t, bad)), nil); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Audit finding R1: a remote provider without prices is flagged.
func TestAIPriceWarning(t *testing.T) {
	for name, tc := range map[string]struct {
		env  map[string]string
		warn bool
	}{
		"anthropic without prices": {map[string]string{"GOMNOM_AI_PROVIDER": "anthropic", "GOMNOM_AI_API_KEY": "k"}, true},
		"public openai":            {map[string]string{"GOMNOM_AI_MODEL": "m", "GOMNOM_AI_API_KEY": "k"}, true},
		"remote compatible":        {map[string]string{"GOMNOM_AI_MODEL": "m", "GOMNOM_AI_BASE_URL": "https://api.example.com/v1"}, true},
		"compose service":          {map[string]string{"GOMNOM_AI_MODEL": "m", "GOMNOM_AI_BASE_URL": "http://ollama:11434/v1"}, false},
		"lan address":              {map[string]string{"GOMNOM_AI_MODEL": "m", "GOMNOM_AI_BASE_URL": "http://192.168.1.20:11434/v1"}, false},
		"priced":                   {map[string]string{"GOMNOM_AI_PROVIDER": "anthropic", "GOMNOM_AI_API_KEY": "k", "GOMNOM_AI_PRICE_INPUT_CENTS": "300"}, false},
	} {
		tc.env["GOMNOM_AI_MODE"] = "internal_provider"
		res, err := Load(lookupMap(noEnvFile(t, tc.env)), nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := strings.Contains(strings.Join(res.Warnings, " "), "AI_PRICE")
		if got != tc.warn {
			t.Errorf("%s: warning %v, want %v (%v)", name, got, tc.warn, res.Warnings)
		}
	}
	res, _ := Load(lookupMap(noEnvFile(t, map[string]string{})), nil)
	if res.Config.AI.MaxRequestsPerMonth != 300 {
		t.Fatalf("default cap: %d", res.Config.AI.MaxRequestsPerMonth)
	}
}
