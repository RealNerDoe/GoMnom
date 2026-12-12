<!--
  Docker Hub description of nerdoe/gomnom.

  Published by .github/workflows/dockerhub-description.yml on every push to
  canon that changes this directory, once the repository variable
  DOCKERHUB_ENABLED is true. Docker Hub does not resolve relative links, so
  use absolute URLs (GitHub links point to the canon branch).
  Limit: 25,000 bytes. The short description lives in short-description.txt
  (max. 100 bytes). Source of the content: README.md and docs/en/.
-->

# GoMnom

Self-hosted, collaborative meal planning for households.

GoMnom runs the weekly cycle of a household:

- **Suggestions:** every week GoMnom proposes dishes from the household's recipes, preferring what was rated well, what has not been eaten for a while and what is fair to everyone. Optional AI can add new recipes.
- **Vote:** every member votes (love, like, neutral, dislike, veto); ties are settled by a runoff or a fair lottery. Allergies and diets are hard rules, never just a vote.
- **Meal plan:** the winners are placed on the week, including batch cooking with leftover days, appliances per day and food-safety hints; portions follow who is at home.
- **Shopping list:** quantities from the plan, minus the pantry, shared live and usable offline in the shop.
- **Ratings:** after cooking, members rate taste and effort; the next suggestions learn from it.
- **Nutrition target (optional):** energy split of protein, fat and carbs, fiber, salt and sugar per portion and food groups per week, shown against the plan. Estimates only, never a hard rule.
- **AI apps (optional):** ChatGPT, Claude and Claude Code connect by address at `/mcp` (MCP with OAuth). They act on behalf of the person who connects them and can search recipes, add new ones from a chat or work on the household's AI jobs. GoMnom checks everything they deliver.
- **Allergies and intolerances:** the 14 EU allergens and single ingredients per person, private and valid in every household of that person.
- Notifications via Web Push and e-mail, quiet hours per member, German and English.

Go · SQLite · Vue 3 PWA · one container, no external database or cloud account · REST API (OpenAPI 3.1) for agents and integrations · runs on a Raspberry Pi.

> **Status:** release candidate `1.0.0-rc13`. Usable; expect small changes until `1.0.0`. Database migrations only go forward and keep your data across releases.

**Source code and full documentation:** [github.com/RealNerDoe/GoMnom](https://github.com/RealNerDoe/GoMnom)

## Tags

| Tag          | Content                                                         |
| ------------ | --------------------------------------------------------------- |
| `1.0.0-rc13` | Release candidate for 1.0. Recommended until `1.0.0` is out     |
| `edge`       | Latest untested state of the main branch, for test servers only |

Release candidates get only their exact tag. From `1.0.0` on there are also `1` (recommended: all releases without breaking changes), `1.0` (latest patch release of a minor version), `1.0.0` (a fixed release) and `latest`.

All images are multi-arch (`linux/amd64`, `linux/arm64`) and include an SBOM and build provenance. The same images are published as `ghcr.io/realnerdoe/gomnom`.

## Quick start with Docker Compose

GoMnom needs HTTPS on a real domain for passkeys and Web Push on phones. This setup puts Caddy in front of it, which gets a certificate automatically (ports 80 and 443 must be reachable).

`compose.yaml`:

```yaml
services:
  gomnom:
    image: nerdoe/gomnom:1.0.0-rc13
    restart: unless-stopped
    user: "1000:1000"
    env_file: .env
    environment:
      GOMNOM_TRUSTED_PROXIES: 172.16.0.0/12
    volumes:
      - ./volumes/gomnom:/data
    read_only: true
    tmpfs: [/tmp]
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    stop_grace_period: 30s

  caddy:
    image: caddy:2
    restart: unless-stopped
    ports: ["80:80", "443:443", "443:443/udp"]
    command: caddy reverse-proxy --from meals.example.org --to gomnom:8080
    volumes:
      - ./volumes/caddy:/data
```

`.env`:

```bash
GOMNOM_PUBLIC_BASE_URL=https://meals.example.org
# E-mail for invitations and notifications (optional, but recommended)
GOMNOM_SMTP_HOST=smtp.example.org
GOMNOM_SMTP_USERNAME=gomnom@example.org
GOMNOM_SMTP_PASSWORD=...
GOMNOM_SMTP_FROM=GoMnom <gomnom@example.org>
```

Start and create the first account:

```bash
mkdir -p volumes/gomnom && sudo chown 1000:1000 volumes/gomnom
docker compose up -d
read -rsp 'Password (at least 12 characters): ' pw; echo
printf '%s\n' "$pw" | docker compose exec -T gomnom /gomnom user create-owner \
  --email you@example.org --name You --household Home --locale en --password-stdin; unset pw
```

Then sign in, add the starter recipes, set the household's schedule and invite the others (*Members → Invite someone*). Without a public domain, run it in the LAN over HTTP (no passkeys, no push on phones) or behind a tunnel such as Tailscale or Cloudflare Tunnel.

## Plain `docker run`

For a quick look on your own machine:

```bash
mkdir -p data
docker run -d --name gomnom --restart unless-stopped \
  --user "$(id -u):$(id -g)" --read-only --tmpfs /tmp \
  --cap-drop ALL --security-opt no-new-privileges:true \
  -v "$PWD/data:/data" -p 127.0.0.1:8080:8080 \
  nerdoe/gomnom:1.0.0-rc13
printf '%s\n' 'a-long-test-password' | docker exec -i gomnom /gomnom user create-owner \
  --email you@example.org --name You --household Home --password-stdin
```

Then open <http://127.0.0.1:8080>.

## Configuration

All settings are environment variables with the prefix `GOMNOM_`, validated at startup. The most important ones:

| Variable                                       | Default                | Meaning                                                                                             |
| ---------------------------------------------- | ---------------------- | --------------------------------------------------------------------------------------------------- |
| `GOMNOM_PUBLIC_BASE_URL`                       | –                      | Public address, e.g. `https://meals.example.org`; links in e-mails                                  |
| `GOMNOM_TRUSTED_PROXIES`                       | –                      | Address range of the reverse proxy (client IPs, HTTPS detection)                                    |
| `GOMNOM_SMTP_HOST` / `_PORT` / `_TLS`          | – / `587` / `starttls` | Mail server; without it there is no e-mail                                                          |
| `GOMNOM_SMTP_USERNAME` / `_PASSWORD` / `_FROM` | –                      | Mail account and sender                                                                             |
| `GOMNOM_VAPID_SUBJECT`                         | –                      | Contact for Web Push, e.g. `mailto:admin@example.org`; the key is generated on first start          |
| `GOMNOM_SIGNUP_ENABLED`                        | `false`                | `true` lets people create an account with their own household                                       |
| `GOMNOM_DEFAULT_TIMEZONE`                      | `Europe/Berlin`        | Time zone of new households                                                                         |
| `GOMNOM_AI_MODE`                               | `external_agent`       | AI only for households that opt in: a local agent fetches jobs via the API, or an internal provider |
| `GOMNOM_MCP_HTTP_ENABLED`                      | `true`                 | MCP endpoint `/mcp` for AI apps; active with an https `GOMNOM_PUBLIC_BASE_URL`                      |
| `GOMNOM_URL_IMPORT_BURST` / `_INTERVAL`        | `30` / `10s`           | Recipe imports from web pages per household in a row, then one per interval                         |
| `GOMNOM_METRICS_LISTEN_ADDR`                   | –                      | Prometheus metrics, e.g. `:9090` (never expose publicly)                                            |
| `GOMNOM_LOG_FORMAT`                            | `json`                 | `text` for humans                                                                                   |

Connecting ChatGPT, Claude or Claude Code: [AI apps](https://github.com/RealNerDoe/GoMnom/blob/canon/docs/en/ai-apps.md). First steps in the app: [Getting started](https://github.com/RealNerDoe/GoMnom/blob/canon/docs/en/getting-started.md).

All options: [Configuration](https://github.com/RealNerDoe/GoMnom/blob/canon/docs/en/README.md#configuration). Operation, proxies, Raspberry Pi and monitoring: [Operations](https://github.com/RealNerDoe/GoMnom/blob/canon/docs/en/operations.md).

## Data and container

- All data is in `/data` (SQLite with WAL). Mount a host directory there; the image declares no `VOLUME`.
- Runtime image `distroless/static:nonroot` (about 30 MB). It runs as any non-root user and works with a read-only root file system and no capabilities.
- Port `8080`; it belongs behind a reverse proxy with TLS. Built-in health check (`gomnom healthcheck`), `/healthz` and `/readyz`.
- Before every migration GoMnom writes a backup to `/data/backups`. Downgrades are not supported: restore that backup with the older image instead.
- Backups and the database contain personal data, including allergies: keep copies encrypted. What is stored and what leaves the instance: [Privacy](https://github.com/RealNerDoe/GoMnom/blob/canon/docs/en/privacy.md).

## Common commands

```bash
docker compose exec gomnom /gomnom backup /data/backups/gomnom-$(date +%F).db   # consistent backup while running
docker compose exec gomnom /gomnom user list                                     # accounts
docker compose exec gomnom /gomnom household list                                # households
docker compose exec gomnom /gomnom version
```

Restore: `docker compose stop gomnom`, then `docker compose run --rm gomnom restore --force /data/backups/<file>`, then start again. All commands: [CLI](https://github.com/RealNerDoe/GoMnom/blob/canon/docs/en/README.md#cli).

## License

[MPL-2.0](https://github.com/RealNerDoe/GoMnom/blob/canon/LICENSE)
