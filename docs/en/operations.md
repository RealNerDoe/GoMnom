# Operations

How to run GoMnom for a household or a small group: installation, reverse proxy, Raspberry Pi, monitoring, backups and upgrades. Configuration keys are listed in the [README](README.md#configuration).

## Requirements

- Docker with Compose, or any container runtime. One container, no external database.
- About 50 MiB of memory at rest, a little more while passwords are hashed (Argon2id, 19 MiB per sign-in, at most two at once).
- A domain with HTTPS for passkeys and Web Push on phones. Plain HTTP works in the LAN for password sign-in.

## Installation with Compose

```bash
mkdir gomnom && cd gomnom
curl -fsSLO https://raw.githubusercontent.com/RealNerDoe/GoMnom/canon/compose.yaml
mkdir -p deploy && curl -fsSL -o deploy/Caddyfile https://raw.githubusercontent.com/RealNerDoe/GoMnom/canon/deploy/Caddyfile
cat > .env <<'ENV'
GOMNOM_IMAGE=nerdoe/gomnom:1
GOMNOM_DOMAIN=meals.example.org
GOMNOM_PUBLIC_BASE_URL=https://meals.example.org
ENV
mkdir -p volumes/gomnom && sudo chown 1000:1000 volumes/gomnom
docker compose --profile proxy up -d
read -rsp 'Password (12+ characters): ' pw; echo
printf '%s\n' "$pw" | docker compose exec -T gomnom /gomnom user create-owner \
  --email you@example.org --name You --household Home --password-stdin; unset pw
```

Then sign in, add the starter recipes, set the household's schedule and invite the others (*Members → Invite someone*).

- Data lives in `./volumes/gomnom`; the container runs as `GOMNOM_UID:GOMNOM_GID` (default 1000:1000) with a read-only root filesystem and no capabilities.
- Images: `nerdoe/gomnom` (Docker Hub) and `ghcr.io/realnerdoe/gomnom`, both multi-arch (amd64, arm64) with SBOM and provenance. Pin a major version (`:1`) or an exact one (`:1.0.0`); until `1.0.0` is out, pin the release candidate (e.g. `:1.0.0-rc13`), since `:1` does not exist yet. `edge` follows the development branch.

## Reverse proxy

The `proxy` profile starts Caddy with automatic HTTPS (ports 80 and 443 must be reachable). With another proxy:

- forward to port 8080 and pass `X-Forwarded-For` and `X-Forwarded-Proto`;
- set `GOMNOM_TRUSTED_PROXIES` to the proxy's address, otherwise client addresses (rate limits) and HTTPS detection are wrong;
- do not buffer `text/event-stream` responses (live shopping list): nginx `proxy_buffering off;` for `/api/v1/households/*/events`, Traefik needs nothing;
- forward `/mcp`, `/oauth/` and `/.well-known/oauth-*` as well (AI apps, [ai-apps.md](ai-apps.md)); a proxy for the whole host does;
- never expose the metrics listener.

### nginx, for example in Plesk

Start GoMnom without the `proxy` profile (`docker compose up -d`); it then listens on `127.0.0.1:8080` only (`GOMNOM_HOST_PORT` changes the port). The `GOMNOM_TRUSTED_PROXIES` default of `compose.yaml` (`172.16.0.0/12`) covers the Docker networks nginx connects through. Get the certificate from the panel (Let's Encrypt) and add to the domain's nginx directives (Plesk: *Apache & nginx Settings → Additional nginx directives*):

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

- If Plesk reports a duplicate `location /`, turn off its proxy mode to Apache or use `location ~ ^/`.
- GoMnom sends `X-Accel-Buffering: no` for live updates, so nginx does not buffer them.
- Compression (gzip, brotli) is fine: nginx turns ETags into weak ones (`W/"v3"`), which GoMnom accepts as the same version.
- Check afterwards: adding a passkey under *Account* works only if `X-Forwarded-Proto` arrives; the logs should show real client addresses, not the same Docker address for every request.

## Secrets

Every setting also accepts `<KEY>_FILE` with the path of a file **inside the container** that holds the value; a trailing line break is removed. Use it for `GOMNOM_SMTP_PASSWORD`, `GOMNOM_OIDC_CLIENT_SECRET`, `GOMNOM_AI_API_KEY`, `GOMNOM_VAPID_PRIVATE_KEY` and `GOMNOM_TOTP_KEY`, for example with a Compose secret:

```yaml
services:
  gomnom:
    environment:
      GOMNOM_SMTP_PASSWORD_FILE: /run/secrets/smtp_password
    secrets: [smtp_password]

secrets:
  smtp_password:
    file: ./secrets/smtp_password   # readable by GOMNOM_UID, e.g. chown 1000:1000 and chmod 600
```

Set either the value or `_FILE`: both at once, even an empty `GOMNOM_SMTP_PASSWORD=` in `.env`, stop the start with an error.

`GOMNOM_TOTP_KEY` encrypts the secrets of authenticator apps ([ADR 0016](adr/0016-two-factor-authentication.md)). Without it, GoMnom generates a key on first start and keeps it in the database; then a stolen backup contains both. Create one with `openssl rand -base64 32`, store it as a secret outside the data volume and keep a copy apart from the backups. If the key is lost or changed, the log reports at startup how many setups cannot be read; those people sign in with a passkey or a recovery code (or `gomnom user reset-2fa`) and set up the app again. Moving a generated key out of the database without new setups: [FAQ](faq.md#how-do-i-move-the-generated-key-out-of-the-database-without-new-setups).

## Raspberry Pi

- Use a 64-bit OS (Raspberry Pi OS 64-bit, Debian arm64); the arm64 image runs on a Pi 3, 4 or 5.
- Put `volumes/` on an SSD or a USB stick of good quality rather than the SD card: SQLite writes in WAL mode are frequent but small.
- Memory is no issue (see the load test below); a Pi Zero 2 W works for a household but is slow at sign-in.
- Without a public domain: run in the LAN on plain HTTP (no passkeys, no push on phones), or use a tunnel (e.g. Tailscale, Cloudflare Tunnel) and set `GOMNOM_PUBLIC_BASE_URL` to its address.

## Monitoring

Set `GOMNOM_METRICS_LISTEN_ADDR=:9090` and scrape that port from Prometheus inside your network:

```yaml
scrape_configs:
  - job_name: gomnom
    static_configs: [{ targets: ["gomnom:9090"] }]
```

| Metric                                                                                                              | Meaning                               |
| ------------------------------------------------------------------------------------------------------------------- | ------------------------------------- |
| `gomnom_build_info`                                                                                                 | version and schema                    |
| `gomnom_http_requests_total`, `gomnom_http_request_duration_seconds`                                                | requests by route and status, latency |
| `gomnom_ai_jobs_total`, `gomnom_ai_provider_requests_total`, `gomnom_ai_tokens_total`, `gomnom_ai_cost_cents_total` | AI jobs and provider usage            |
| Go runtime and process metrics                                                                                      | memory, goroutines, file descriptors  |

Useful alerts: no successful scrape for 10 minutes; 5xx rate above a few percent; `gomnom_ai_provider_requests_total{outcome="error"}` rising. `/healthz` (process) and `/readyz` (database and schema) serve container health checks; the image has a `HEALTHCHECK`.

Logs go to stdout as JSON (`GOMNOM_LOG_FORMAT=text` for people). They contain request IDs and client addresses, never tokens or passwords.

## Backups

- Before every migration GoMnom writes a backup to `GOMNOM_BACKUP_DIR` (default `volumes/gomnom/backups`).
- Regular backups while it runs, e.g. daily by cron:

  ```bash
  docker compose exec -T gomnom /gomnom backup /data/backups/gomnom-$(date +%F).db
  find volumes/gomnom/backups -name 'gomnom-*.db' -mtime +14 -delete
  ```

  Backups are consistent (SQLite `VACUUM INTO`) and contain personal data, including allergies: copy them off the machine encrypted (e.g. restic, borg).
- Restore: `docker compose stop gomnom`, then `docker compose run --rm gomnom restore --force /data/backups/<file>`, then start again. Migrations run on start.
- CI restores a backup of the previous release into every build (`scripts/upgrade-test.sh`), so backups survive upgrades. Test your own restore now and then on a second machine.

## Upgrades

```bash
docker compose pull && docker compose up -d
```

- Migrations run on start after an automatic backup. Read the release notes before major versions.
- Downgrades are not supported: the database schema only moves forward. To go back, restore the backup written before the migration with the older image.
- Push subscriptions survive upgrades as long as the VAPID key stays (it is kept in the database or in `GOMNOM_VAPID_PRIVATE_KEY_FILE`). The same applies to authenticator apps and `GOMNOM_TOTP_KEY`.

## Hosting for several households

- `GOMNOM_SIGNUP_ENABLED=true` lets people create an account with a household of their own; otherwise accounts come only from invitations and `gomnom user create-owner`.
- Quotas: `GOMNOM_QUOTA_HOUSEHOLDS_PER_USER`, `GOMNOM_QUOTA_MEMBERS_PER_HOUSEHOLD`, `GOMNOM_QUOTA_RECIPES_PER_HOUSEHOLD`.
- Operator CLI: `gomnom user list|disable|enable`, `gomnom household list|delete`, `gomnom user set-password`, `gomnom user reset-2fa`.
- `GOMNOM_REQUIRE_2FA=managers` (or `all`) requires an authenticator app from everyone who manages a household and signs in with a password.
- Rate limits: 20 sign-ins per minute and address (then one per minute); 5 attempts per account, counted before the check and reset after a successful sign-in, then one every 5 minutes. Anyone who knows an e-mail address can therefore block password sign-in for that account for a few minutes; passkeys and single sign-on keep working. That is the price for making password guessing impractical; URL imports per household 30 in a row, then one every 10 seconds (`GOMNOM_URL_IMPORT_BURST`, `GOMNOM_URL_IMPORT_INTERVAL`); limits for test messages and confirmation mails (per member), invitation mails (per member and household) and password changes (5 at once per account, then one every 15 minutes).

## Load test

`scripts/loadtest/run.sh <image> [cpus] [memory] [users]` starts the image with a resource budget, prepares a household with a published plan and lets k6 users read the vote, plan, shopping list, recipes, pantry and ratings and check shopping items (one request every ~125 ms per user).

| Budget                  | Users | Requests/s | p95 read | p95 write | Errors | Memory |
| ----------------------- | ----- | ---------- | -------- | --------- | ------ | ------ |
| 1 CPU (x86), 1 GiB      | 20    | 147        | 8 ms     | 4 ms      | 0 %    | 43 MiB |
| 0.25 CPU (x86), 512 MiB | 50    | 113        | 690 ms   | 1.4 s     | 0 %    | –      |

A household produces a few requests per minute; even the quarter core handles far more than many households at once. These runs approximate a Pi with CPU limits on an x86 host; measurements on real Raspberry Pi hardware are still to be added.
