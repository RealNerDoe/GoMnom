// SPDX-License-Identifier: MPL-2.0

// Package config loads and validates the process configuration.
//
// Sources, in order of precedence:
//  1. the real process environment,
//  2. an optional dotenv file (GOMNOM_ENV_FILE, default ".env"),
//  3. built-in defaults.
//
// Every key can alternatively be given as KEY_FILE pointing to a file whose
// content is used as the value (for secrets mounted by Docker or systemd).
// Household-specific settings (schedules, devices, notification targets) live
// in the database, not here.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/auth"
)

// Prefix is the common prefix of all configuration keys.
const Prefix = "GOMNOM_"

// AI modes. The core never depends on a specific mode being available.
const (
	AIModeDisabled         = "disabled"
	AIModeExternalAgent    = "external_agent"
	AIModeInternalProvider = "internal_provider"
)

// Config is the validated process configuration.
type Config struct {
	ListenAddr           string
	PublicBaseURL        *url.URL // nil when not configured
	UIEnabled            bool
	DBPath               string
	BackupDir            string
	DefaultTimezone      *time.Location
	AIMode               string
	NotificationsEnabled bool
	LogLevel             string
	LogFormat            string
	TrustedProxies       []netip.Prefix
	MetricsListenAddr    string // empty disables the metrics listener
	ShutdownTimeout      time.Duration
	OIDC                 OIDC
	URLImport            URLImport
	AI                   AI
	SMTP                 SMTP
	// FrontendURL is an external PWA for links in notifications when this
	// instance runs headless.
	FrontendURL *url.URL
	VAPID       VAPID
	// SignupEnabled lets anyone create an account with a household
	// (hosting); off by default, then only invitations and the CLI do.
	SignupEnabled bool
	Quotas        Quotas
	// MCPHTTPEnabled allows the remote MCP endpoint with its OAuth server
	// (ADR 0013); see MCPHTTP for when it is actually on.
	MCPHTTPEnabled bool
	// Require2FA is off, managers or all (ADR 0016).
	Require2FA string
	// TOTPKey encrypts TOTP secrets (32 bytes, base64 or hex); empty means
	// a key generated on first start and kept in the database.
	TOTPKey string
}

// MCPHTTP reports whether the remote MCP endpoint is on: it needs a public
// https base URL (or a loopback one for local tests) as OAuth issuer and
// a PWA for the consent page.
func (c Config) MCPHTTP() bool {
	if !c.MCPHTTPEnabled || c.PublicBaseURL == nil || (!c.UIEnabled && c.FrontendURL == nil) {
		return false
	}
	return c.PublicBaseURL.Scheme == "https" || isLocalHost(c.PublicBaseURL.Hostname())
}

// Quotas limit accounts and households; 0 means no limit.
type Quotas struct {
	HouseholdsPerUser   int
	MembersPerHousehold int
	RecipesPerHousehold int
}

// SMTP configures outgoing e-mail; an empty host disables e-mail.
type SMTP struct {
	Host     string
	Port     int
	Username string
	Password string
	From     *mail.Address
	TLS      string // starttls, tls or none
}

// Enabled reports whether e-mail can be sent.
func (s SMTP) Enabled() bool { return s.Host != "" }

// VAPID configures Web Push. Without a private key the instance generates
// one on first start and keeps it in the database.
type VAPID struct {
	PrivateKey string
	Subject    string // mailto: or https: contact for push services
}

// AI providers for the internal worker.
const (
	AIProviderOpenAI    = "openai" // any OpenAI-compatible server, e.g. Ollama
	AIProviderAnthropic = "anthropic"
)

// AI configures the direct provider used in internal_provider mode.
// Households still have to opt in (E21); keys never leave the instance
// configuration.
type AI struct {
	Provider        string
	BaseURL         string // empty: the provider's public API
	APIKey          string
	Model           string
	Timeout         time.Duration // per request
	MaxRetries      int           // on timeouts, 429 and 5xx
	MaxOutputTokens int
	// Prices in cents per million tokens, for budgets; 0 for local models.
	PriceInputCents  int
	PriceOutputCents int
	// MaxRequestsPerMonth caps provider requests per household and
	// calendar month regardless of prices; 0 means no cap.
	MaxRequestsPerMonth int
}

// DefaultAnthropicModel is used when AI_MODEL is empty.
const DefaultAnthropicModel = "claude-opus-5-5"

// URLImport configures importing recipes from web pages.
type URLImport struct {
	Enabled bool
	// AllowedNetworks may be reached although not public, e.g. a recipe
	// server in the LAN. Everything else non-public is always blocked.
	AllowedNetworks []netip.Prefix
	// Burst imports in a row per household, then one every Interval.
	// Zero values mean the defaults (30 and 10 s).
	Burst    int
	Interval time.Duration
}

// OIDC configures the optional sign-in through an OpenID Connect provider.
type OIDC struct {
	IssuerURL    string // empty disables OIDC
	ClientID     string
	ClientSecret string
	DisplayName  string   // label of the sign-in button, e.g. "Pocket ID"
	Scopes       []string // always includes openid
}

// Enabled reports whether OIDC sign-in is configured.
func (o OIDC) Enabled() bool { return o.IssuerURL != "" }

// known lists every supported key (without prefix) and its default value.
var known = map[string]string{
	"LISTEN_ADDR":                 ":8080",
	"PUBLIC_BASE_URL":             "",
	"UI_ENABLED":                  "true",
	"MCP_HTTP_ENABLED":            "true",
	"DB_PATH":                     "data/gomnom.db",
	"BACKUP_DIR":                  "",
	"DEFAULT_TIMEZONE":            "Europe/Berlin",
	"AI_MODE":                     AIModeExternalAgent,
	"NOTIFICATIONS_ENABLED":       "true",
	"LOG_LEVEL":                   "info",
	"LOG_FORMAT":                  "json",
	"TRUSTED_PROXIES":             "",
	"METRICS_LISTEN_ADDR":         "",
	"SHUTDOWN_TIMEOUT":            "20s",
	"OIDC_ISSUER_URL":             "",
	"OIDC_CLIENT_ID":              "",
	"OIDC_CLIENT_SECRET":          "",
	"OIDC_DISPLAY_NAME":           "Single sign-on",
	"OIDC_SCOPES":                 "openid email profile",
	"URL_IMPORT_ENABLED":          "true",
	"URL_IMPORT_ALLOWED_NETWORKS": "",
	"URL_IMPORT_BURST":            "30",
	"URL_IMPORT_INTERVAL":         "10s",
	"AI_PROVIDER":                 AIProviderOpenAI,
	"AI_BASE_URL":                 "",
	"AI_API_KEY":                  "",
	"AI_MODEL":                    "",
	"AI_TIMEOUT":                  "90s",
	"AI_MAX_RETRIES":              "2",
	"AI_MAX_OUTPUT_TOKENS":        "16000",
	"AI_PRICE_INPUT_CENTS":        "0",
	"AI_PRICE_OUTPUT_CENTS":       "0",
	"AI_MAX_REQUESTS_PER_MONTH":   "300",
	"SMTP_HOST":                   "",
	"SMTP_PORT":                   "587",
	"SMTP_USERNAME":               "",
	"SMTP_PASSWORD":               "",
	"SMTP_FROM":                   "",
	"SMTP_TLS":                    "starttls",
	"FRONTEND_URL":                "",
	"VAPID_PRIVATE_KEY":           "",
	"VAPID_SUBJECT":               "",
	"SIGNUP_ENABLED":              "false",
	"QUOTA_HOUSEHOLDS_PER_USER":   "10",
	"QUOTA_MEMBERS_PER_HOUSEHOLD": "20",
	"QUOTA_RECIPES_PER_HOUSEHOLD": "5000",
	"REQUIRE_2FA":                 "off",
	"TOTP_KEY":                    "",
	"ENV_FILE":                    ".env",
}

// LookupFunc returns the value of an environment variable and whether it is set.
type LookupFunc func(key string) (string, bool)

// Result carries the configuration plus non-fatal findings for the log.
type Result struct {
	Config   Config
	Warnings []string
}

// FromEnvironment loads the configuration from the real process environment
// and the optional dotenv file.
func FromEnvironment() (Result, error) {
	return Load(os.LookupEnv, os.Environ())
}

// Load builds the configuration. environ is used only to detect unknown
// GOMNOM_* keys (typos); pass nil to skip that check.
func Load(lookup LookupFunc, environ []string) (Result, error) {
	var res Result

	envFile, _ := lookup(Prefix + "ENV_FILE")
	explicitEnvFile := envFile != ""
	if !explicitEnvFile {
		envFile = known["ENV_FILE"]
	}
	fileVals, err := readDotenv(envFile)
	switch {
	case errors.Is(err, os.ErrNotExist) && !explicitEnvFile:
		fileVals = nil // the default .env is optional
	case err != nil:
		return res, fmt.Errorf("read env file %s: %w", envFile, err)
	}

	merged := func(key string) (string, bool) {
		if v, ok := lookup(key); ok {
			return v, true
		}
		v, ok := fileVals[key]
		return v, ok
	}

	keys := make([]string, 0, len(environ)+len(fileVals))
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		keys = append(keys, k)
	}
	for k := range fileVals {
		keys = append(keys, k)
	}
	res.Warnings = unknownKeys(keys)

	p := parser{get: merged}
	c := &res.Config
	c.ListenAddr = p.addr("LISTEN_ADDR", true)
	c.PublicBaseURL = p.baseURL("PUBLIC_BASE_URL")
	c.UIEnabled = p.boolean("UI_ENABLED")
	c.DBPath = p.str("DB_PATH")
	c.BackupDir = p.str("BACKUP_DIR")
	if c.BackupDir == "" && c.DBPath != "" {
		c.BackupDir = filepath.Join(filepath.Dir(c.DBPath), "backups")
	}
	c.DefaultTimezone = p.location("DEFAULT_TIMEZONE")
	c.AIMode = p.oneOf("AI_MODE", AIModeDisabled, AIModeExternalAgent, AIModeInternalProvider)
	c.NotificationsEnabled = p.boolean("NOTIFICATIONS_ENABLED")
	c.LogLevel = p.oneOf("LOG_LEVEL", "debug", "info", "warn", "error")
	c.LogFormat = p.oneOf("LOG_FORMAT", "json", "text")
	c.TrustedProxies = p.prefixes("TRUSTED_PROXIES")
	c.MetricsListenAddr = p.addr("METRICS_LISTEN_ADDR", false)
	c.ShutdownTimeout = p.duration("SHUTDOWN_TIMEOUT")
	c.OIDC = p.oidc()
	c.URLImport = URLImport{Enabled: p.boolean("URL_IMPORT_ENABLED"), AllowedNetworks: p.prefixes("URL_IMPORT_ALLOWED_NETWORKS"),
		Burst: p.integer("URL_IMPORT_BURST", 1, 1000), Interval: p.duration("URL_IMPORT_INTERVAL")}
	c.AI = p.ai(c.AIMode == AIModeInternalProvider)
	if c.AIMode == AIModeInternalProvider {
		res.Warnings = append(res.Warnings, aiWarnings(c.AI)...)
	}
	c.SMTP = p.smtp()
	res.Warnings = append(res.Warnings, smtpWarnings(c.SMTP)...)
	c.SignupEnabled = p.boolean("SIGNUP_ENABLED")
	c.MCPHTTPEnabled = p.boolean("MCP_HTTP_ENABLED")
	c.Quotas = Quotas{HouseholdsPerUser: p.integer("QUOTA_HOUSEHOLDS_PER_USER", 0, 1000),
		MembersPerHousehold: p.integer("QUOTA_MEMBERS_PER_HOUSEHOLD", 0, 1000), RecipesPerHousehold: p.integer("QUOTA_RECIPES_PER_HOUSEHOLD", 0, 100000)}
	c.FrontendURL = p.baseURL("FRONTEND_URL")
	c.Require2FA = p.oneOf("REQUIRE_2FA", "off", "managers", "all")
	if c.TOTPKey = strings.TrimSpace(p.raw("TOTP_KEY")); c.TOTPKey != "" {
		if _, err := auth.ParseKey(c.TOTPKey); err != nil {
			p.fail("TOTP_KEY", err.Error())
		}
	}
	c.VAPID = VAPID{PrivateKey: p.str("VAPID_PRIVATE_KEY"), Subject: p.str("VAPID_SUBJECT")}
	if c.VAPID.Subject == "" {
		c.VAPID.Subject = defaultVAPIDSubject(c)
	} else if !strings.HasPrefix(c.VAPID.Subject, "mailto:") && !strings.HasPrefix(c.VAPID.Subject, "https://") {
		p.fail("VAPID_SUBJECT", "must start with mailto: or https://")
	}

	if c.DBPath == "" {
		p.fail("DB_PATH", "must not be empty")
	}
	if c.DBPath == ":memory:" {
		p.fail("DB_PATH", "in-memory databases are not supported")
	}
	if c.MetricsListenAddr != "" && c.MetricsListenAddr == c.ListenAddr {
		p.fail("METRICS_LISTEN_ADDR", "must differ from LISTEN_ADDR")
	}
	if len(p.errs) > 0 {
		return res, errors.Join(p.errs...)
	}
	return res, nil
}

// composeKeys are read by Docker Compose to fill in compose.yaml (image,
// Caddy domain, host port, user). The shared .env also reaches the
// container through env_file, so they are expected there and not warned
// about; GoMnom itself does not use them.
var composeKeys = map[string]bool{"IMAGE": true, "DOMAIN": true, "HOST_PORT": true, "UID": true, "GID": true}

func unknownKeys(keys []string) []string {
	seen := map[string]bool{}
	var warnings []string
	for _, k := range keys {
		if !strings.HasPrefix(k, Prefix) || seen[k] {
			continue
		}
		seen[k] = true
		name := strings.TrimPrefix(k, Prefix)
		_, direct := known[name]
		_, viaFile := known[strings.TrimSuffix(name, "_FILE")]
		if !direct && !viaFile && !composeKeys[name] {
			warnings = append(warnings, fmt.Sprintf("unknown configuration key %s is ignored", k))
		}
	}
	sort.Strings(warnings)
	return warnings
}

type parser struct {
	get  LookupFunc
	errs []error
}

func (p *parser) fail(name, msg string) {
	p.errs = append(p.errs, fmt.Errorf("%s%s: %s", Prefix, name, msg))
}

// raw returns the configured value, honoring KEY_FILE, or the default.
func (p *parser) raw(name string) string {
	key := Prefix + name
	val, hasVal := p.get(key)
	file, hasFile := p.get(key + "_FILE")
	switch {
	case hasVal && hasFile && file != "":
		p.fail(name, "set either the value or "+key+"_FILE, not both")
		return known[name]
	case hasFile && file != "":
		b, err := os.ReadFile(file)
		if err != nil {
			p.fail(name+"_FILE", err.Error())
			return known[name]
		}
		return strings.TrimRight(string(b), "\r\n")
	case hasVal:
		return val
	default:
		return known[name]
	}
}

func (p *parser) str(name string) string { return strings.TrimSpace(p.raw(name)) }

func (p *parser) boolean(name string) bool {
	v := p.str(name)
	b, err := strconv.ParseBool(v)
	if err != nil {
		p.fail(name, fmt.Sprintf("%q is not a boolean (use true or false)", v))
		return false
	}
	return b
}

func (p *parser) oneOf(name string, allowed ...string) string {
	v := strings.ToLower(p.str(name))
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	p.fail(name, fmt.Sprintf("%q is not one of %s", v, strings.Join(allowed, ", ")))
	return ""
}

func (p *parser) addr(name string, required bool) string {
	v := p.str(name)
	if v == "" {
		if required {
			p.fail(name, "must not be empty")
		}
		return ""
	}
	_, port, err := net.SplitHostPort(v)
	if err != nil {
		p.fail(name, fmt.Sprintf("%q is not host:port (%v)", v, err))
		return ""
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		p.fail(name, fmt.Sprintf("port %q is invalid", port))
		return ""
	}
	return v
}

func (p *parser) baseURL(name string) *url.URL {
	v := p.str(name)
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		p.fail(name, fmt.Sprintf("%q must be an absolute http(s) URL", v))
		return nil
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		p.fail(name, "must not contain credentials, a query or a fragment")
		return nil
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u
}

func (p *parser) location(name string) *time.Location {
	v := p.str(name)
	loc, err := time.LoadLocation(v)
	if err != nil || v == "" || v == "Local" {
		p.fail(name, fmt.Sprintf("%q is not an IANA time zone such as Europe/Berlin", v))
		return time.UTC
	}
	return loc
}

func (p *parser) duration(name string) time.Duration {
	v := p.str(name)
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		p.fail(name, fmt.Sprintf("%q is not a positive duration such as 20s", v))
		return 0
	}
	return d
}

func (p *parser) oidc() OIDC {
	o := OIDC{
		IssuerURL:    strings.TrimRight(p.str("OIDC_ISSUER_URL"), "/"),
		ClientID:     p.str("OIDC_CLIENT_ID"),
		ClientSecret: p.raw("OIDC_CLIENT_SECRET"),
		DisplayName:  p.str("OIDC_DISPLAY_NAME"),
	}
	if o.IssuerURL == "" {
		return OIDC{}
	}
	u, err := url.Parse(o.IssuerURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && (u.Scheme != "http" || !isLocalHost(u.Hostname()))) {
		p.fail("OIDC_ISSUER_URL", "must be an https URL (http only for localhost)")
	}
	if o.ClientID == "" {
		p.fail("OIDC_CLIENT_ID", "is required when OIDC_ISSUER_URL is set")
	}
	if o.DisplayName == "" {
		o.DisplayName = known["OIDC_DISPLAY_NAME"]
	}
	o.Scopes = []string{"openid"}
	for _, s := range strings.Fields(p.str("OIDC_SCOPES")) {
		if s != "openid" {
			o.Scopes = append(o.Scopes, s)
		}
	}
	return o
}

func (p *parser) integer(name string, lo, hi int) int {
	v, err := strconv.Atoi(p.str(name))
	if err != nil || v < lo || v > hi {
		p.fail(name, fmt.Sprintf("must be a whole number between %d and %d", lo, hi))
		return 0
	}
	return v
}

func (p *parser) ai(required bool) AI {
	a := AI{
		Provider:            p.oneOf("AI_PROVIDER", AIProviderOpenAI, AIProviderAnthropic),
		BaseURL:             strings.TrimRight(p.str("AI_BASE_URL"), "/"),
		APIKey:              p.str("AI_API_KEY"),
		Model:               p.str("AI_MODEL"),
		Timeout:             p.duration("AI_TIMEOUT"),
		MaxRetries:          p.integer("AI_MAX_RETRIES", 0, 10),
		MaxOutputTokens:     p.integer("AI_MAX_OUTPUT_TOKENS", 1000, 128000),
		PriceInputCents:     p.integer("AI_PRICE_INPUT_CENTS", 0, 1_000_000),
		PriceOutputCents:    p.integer("AI_PRICE_OUTPUT_CENTS", 0, 1_000_000),
		MaxRequestsPerMonth: p.integer("AI_MAX_REQUESTS_PER_MONTH", 0, 100_000),
	}
	if a.BaseURL != "" {
		u, err := url.Parse(a.BaseURL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			p.fail("AI_BASE_URL", "must be an http(s) URL")
		}
	}
	if a.Model == "" && a.Provider == AIProviderAnthropic {
		a.Model = DefaultAnthropicModel
	}
	if !required {
		return a
	}
	if a.Model == "" {
		p.fail("AI_MODEL", "is required for the openai provider in internal_provider mode")
	}
	if a.Provider == AIProviderOpenAI && a.BaseURL == "" && a.APIKey == "" {
		p.fail("AI_API_KEY", "is required for the public OpenAI API; set AI_BASE_URL for a local server")
	}
	if a.Provider == AIProviderAnthropic && a.APIKey == "" {
		p.fail("AI_API_KEY", "is required for the anthropic provider")
	}
	return a
}

// smtpWarnings flags port and TLS mode that do not fit together: port 465
// speaks TLS from the start, 587 expects STARTTLS. The wrong pair ends in a
// read timeout that does not say why. Only a warning: some providers use
// other conventions.
// aiWarnings flags a provider that probably costs money while no prices
// are set: the monthly budget then never runs out (only the request cap
// limits it).
func aiWarnings(a AI) []string {
	if a.PriceInputCents != 0 || a.PriceOutputCents != 0 || !paidProvider(a) {
		return nil
	}
	return []string{"GOMNOM_AI_PRICE_INPUT_CENTS and GOMNOM_AI_PRICE_OUTPUT_CENTS are 0 for a remote AI provider: the monthly budget " +
		"cannot limit costs; only GOMNOM_AI_MAX_REQUESTS_PER_MONTH does. Set the provider's prices."}
}

// paidProvider reports whether the provider is a public API rather than a
// model in the local network: Anthropic, the public OpenAI API, or a base
// URL whose host is a public name or address.
func paidProvider(a AI) bool {
	if a.Provider == AIProviderAnthropic || a.BaseURL == "" {
		return true
	}
	u, err := url.Parse(a.BaseURL)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		return !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast()
	}
	if !strings.Contains(host, ".") || isLocalHost(host) {
		return false // e.g. a Compose service such as "ollama"
	}
	for _, suffix := range []string{".local", ".lan", ".home.arpa", ".internal", ".localhost"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	return true
}

func smtpWarnings(s SMTP) []string {
	switch {
	case s.Host == "":
		return nil
	case s.Port == 465 && s.TLS == "starttls":
		return []string{"GOMNOM_SMTP_PORT=465 usually needs GOMNOM_SMTP_TLS=tls (TLS from the start); with starttls the connection times out"}
	case s.Port == 587 && s.TLS == "tls":
		return []string{"GOMNOM_SMTP_PORT=587 usually needs GOMNOM_SMTP_TLS=starttls; with tls the connection fails"}
	}
	return nil
}

func (p *parser) smtp() SMTP {
	s := SMTP{Host: p.str("SMTP_HOST"), Port: p.integer("SMTP_PORT", 1, 65535), Username: p.str("SMTP_USERNAME"),
		Password: p.raw("SMTP_PASSWORD"), TLS: p.oneOf("SMTP_TLS", "starttls", "tls", "none")}
	from := p.str("SMTP_FROM")
	if s.Host == "" {
		return SMTP{}
	}
	a, err := mail.ParseAddress(from)
	if err != nil {
		p.fail("SMTP_FROM", "must be an address such as GoMnom <gomnom@example.org> when SMTP_HOST is set")
	} else {
		s.From = a
	}
	return s
}

// defaultVAPIDSubject: the public https URL, else the sender address,
// else the project page.
func defaultVAPIDSubject(c *Config) string {
	switch {
	case c.PublicBaseURL != nil && c.PublicBaseURL.Scheme == "https":
		return c.PublicBaseURL.String()
	case c.SMTP.From != nil:
		return "mailto:" + c.SMTP.From.Address
	}
	return "https://github.com/RealNerDoe/GoMnom"
}

func isLocalHost(h string) bool {
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func (p *parser) prefixes(name string) []netip.Prefix {
	v := p.str(name)
	if v == "" {
		return nil
	}
	var out []netip.Prefix
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			addr, err := netip.ParseAddr(part)
			if err != nil {
				p.fail(name, fmt.Sprintf("%q is neither an IP address nor a CIDR prefix", part))
				continue
			}
			out = append(out, netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen()))
			continue
		}
		pref, err := netip.ParsePrefix(part)
		if err != nil {
			p.fail(name, fmt.Sprintf("%q is not a CIDR prefix", part))
			continue
		}
		out = append(out, pref.Masked())
	}
	return out
}
