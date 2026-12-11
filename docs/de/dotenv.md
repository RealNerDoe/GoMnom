# Beispiel-`.env`

Eine vollständige, kommentierte `.env` mit allen Einstellungen, die GoMnom kennt. Übernimm, was du brauchst, in deine `.env` (oder `.env.example`); weggelassene Schlüssel behalten ihren Standard. Alle Einstellungen mit Bedeutung: [Konfiguration](README.md#konfiguration).

- Die echte Prozessumgebung gewinnt gegenüber der Datei.
- Jeder Schlüssel akzeptiert auch `<KEY>_FILE` mit dem Pfad einer Datei, die den Wert enthält. Das ist für Geheimnisse gedacht (`GOMNOM_SMTP_PASSWORD`, `GOMNOM_OIDC_CLIENT_SECRET`, `GOMNOM_AI_API_KEY`, `GOMNOM_VAPID_PRIVATE_KEY`, `GOMNOM_TOTP_KEY`). Entweder den Wert oder `_FILE` setzen, nie beides, auch keinen leeren Wert.
- Unbekannte `GOMNOM_*`-Schlüssel landen als Warnung im Log, so fallen Tippfehler beim Start auf.

Diese Seite wird mit jeder neuen Einstellung ergänzt. Die Liste der Änderungen unten zeigt, was nach einem Upgrade dazukommt.

## Änderungen nach Version

| Version     | Neue Schlüssel                                          | Hinweis                                                                           |
| ----------- | ------------------------------------------------------- | --------------------------------------------------------------------------------- |
| `1.0.0-rc7` | `GOMNOM_AI_MAX_REQUESTS_PER_MONTH`                      | Anfragegrenze für direkte KI-Provider (Security-Audit R1)                         |
| `1.0.0-rc6` | `GOMNOM_REQUIRE_2FA`, `GOMNOM_TOTP_KEY`                 | Zwei-Faktor-Anmeldung ([ADR 0016](adr/0016-two-factor-authentication.md))         |
| `1.0.0-rc4` | `GOMNOM_MCP_HTTP_ENABLED`                               | Entfernter MCP-Endpunkt für KI-Apps ([ADR 0013](adr/0013-remote-mcp-endpoint.md)) |
| `1.0.0-rc4` | `GOMNOM_URL_IMPORT_BURST`, `GOMNOM_URL_IMPORT_INTERVAL` | Tempo der URL-Importe pro Haushalt                                                |
| `1.0.0-rc1` | alle übrigen                                            | Erster Release Candidate                                                          |

## Beispiel

Die Kommentare sind auf Englisch, wie in der `.env.example` des Repositorys.

```dotenv
# GoMnom configuration example. Copy to .env and adjust; .env is not committed.
# The real process environment takes precedence over this file. Every key can
# also be given as <KEY>_FILE pointing to a file with the value (secrets).
# All options: docs/en/README.md#configuration

# --- server -------------------------------------------------------------------
# Address the HTTP server listens on.
GOMNOM_LISTEN_ADDR=:8080
# Public URL of this instance: links in notifications and e-mails, passkey
# relying party, OAuth issuer for AI apps. Recommended.
GOMNOM_PUBLIC_BASE_URL=https://meals.example.org
# Serve the PWA (false = API-only/headless mode).
GOMNOM_UI_ENABLED=true
# Headless only: external PWA for links in notifications.
#GOMNOM_FRONTEND_URL=https://app.example.org
# SQLite database file and backup directory (default: <db dir>/backups).
GOMNOM_DB_PATH=/data/gomnom.db
#GOMNOM_BACKUP_DIR=/data/backups
# Default time zone for new households.
GOMNOM_DEFAULT_TIMEZONE=Europe/Berlin
# debug | info | warn | error, and json | text
GOMNOM_LOG_LEVEL=info
GOMNOM_LOG_FORMAT=json
# Reverse proxies whose X-Forwarded-For/-Proto headers are trusted (IPs or CIDRs).
#GOMNOM_TRUSTED_PROXIES=172.16.0.0/12
# Separate listener for Prometheus metrics; empty disables it. Never public.
#GOMNOM_METRICS_LISTEN_ADDR=:9090
GOMNOM_SHUTDOWN_TIMEOUT=20s

# --- accounts and sign-in -------------------------------------------------------
# Let anyone create an account with a household of their own (hosting).
# Off: accounts only through invitations and the CLI.
GOMNOM_SIGNUP_ENABLED=false
# Require a second factor: off | managers (owners and admins) | all.
# Accounts with a password then need an authenticator app (TOTP).
GOMNOM_REQUIRE_2FA=off
# Key for the authenticator app secrets: 32 bytes as base64 or 64 hex
# characters (openssl rand -base64 32). Keep it apart from backups; empty:
# generated on first start and kept in the database. Changing it invalidates
# all authenticator app setups.
#GOMNOM_TOTP_KEY_FILE=/run/secrets/gomnom_totp_key
# Optional OpenID Connect sign-in (Pocket ID, Authelia, Authentik, Keycloak, ...).
# Redirect URI to register: <GOMNOM_PUBLIC_BASE_URL>/api/v1/auth/oidc/callback
#GOMNOM_OIDC_ISSUER_URL=https://id.example.org
#GOMNOM_OIDC_CLIENT_ID=gomnom
#GOMNOM_OIDC_CLIENT_SECRET_FILE=/run/secrets/gomnom_oidc_secret
#GOMNOM_OIDC_DISPLAY_NAME=Pocket ID
#GOMNOM_OIDC_SCOPES=openid email profile

# --- limits ---------------------------------------------------------------------
# 0 = no limit (recipes: the built-in maximum of 5000).
GOMNOM_QUOTA_HOUSEHOLDS_PER_USER=10
GOMNOM_QUOTA_MEMBERS_PER_HOUSEHOLD=20
GOMNOM_QUOTA_RECIPES_PER_HOUSEHOLD=5000

# --- recipe import from web pages -----------------------------------------------
GOMNOM_URL_IMPORT_ENABLED=true
# Non-public networks imports may reach, e.g. a recipe server in the LAN.
#GOMNOM_URL_IMPORT_ALLOWED_NETWORKS=192.168.1.20/32
# Imports per household in a row, then one more per interval.
GOMNOM_URL_IMPORT_BURST=30
GOMNOM_URL_IMPORT_INTERVAL=10s

# --- AI -------------------------------------------------------------------------
# disabled | external_agent | internal_provider
GOMNOM_AI_MODE=external_agent
# Remote MCP endpoint /mcp for AI apps (needs an https public URL and the PWA).
GOMNOM_MCP_HTTP_ENABLED=true
# Only for internal_provider: openai (any OpenAI-compatible server such as
# Ollama) or anthropic.
#GOMNOM_AI_PROVIDER=openai
#GOMNOM_AI_BASE_URL=http://ollama:11434/v1
#GOMNOM_AI_API_KEY_FILE=/run/secrets/gomnom_ai_key
#GOMNOM_AI_MODEL=qwen3:14b
#GOMNOM_AI_TIMEOUT=90s
#GOMNOM_AI_MAX_RETRIES=2
#GOMNOM_AI_MAX_OUTPUT_TOKENS=16000
# Cents per million tokens, for budgets and metrics (0 for local models).
#GOMNOM_AI_PRICE_INPUT_CENTS=0
#GOMNOM_AI_PRICE_OUTPUT_CENTS=0
# Provider requests per household and month, independent of prices (0 = no cap).
GOMNOM_AI_MAX_REQUESTS_PER_MONTH=300

# --- notifications --------------------------------------------------------------
GOMNOM_NOTIFICATIONS_ENABLED=true
# E-mail; without a host, invitations work as links only.
#GOMNOM_SMTP_HOST=smtp.example.org
#GOMNOM_SMTP_PORT=587
# starttls (port 587) | tls (port 465) | none (local test servers only)
#GOMNOM_SMTP_TLS=starttls
#GOMNOM_SMTP_USERNAME=gomnom@example.org
#GOMNOM_SMTP_PASSWORD_FILE=/run/secrets/gomnom_smtp_password
#GOMNOM_SMTP_FROM=GoMnom <gomnom@example.org>
# Web Push key (base64url); empty: generated and kept in the database.
#GOMNOM_VAPID_PRIVATE_KEY_FILE=/run/secrets/gomnom_vapid_key
# Contact for push services; default: public URL or the sender's address.
#GOMNOM_VAPID_SUBJECT=mailto:admin@example.org

# --- docker compose only --------------------------------------------------------
# Image to run; pin a version (until 1.0.0 the latest release candidate).
#GOMNOM_IMAGE=nerdoe/gomnom:1.0.0-rc11
# Port on 127.0.0.1 of the host.
#GOMNOM_HOST_PORT=8080
# Owner of ./volumes/gomnom on the host.
#GOMNOM_UID=1000
#GOMNOM_GID=1000
# Domain for the optional Caddy reverse proxy (profile "proxy").
#GOMNOM_DOMAIN=meals.example.org
```

`GOMNOM_ENV_FILE` (Standard `.env`) benennt die Datei selbst und wirkt deshalb nur in der echten Umgebung, nicht in der Datei.
