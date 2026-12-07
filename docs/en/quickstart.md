# Quick start

Try GoMnom on your own computer in five minutes, with a mail catcher for invitations and confirmations. For a real installation with a domain and HTTPS, see [operations](operations.md).

Requirements: Docker with Compose.

## 1. Directory and settings

```bash
mkdir -p ~/gomnom-test && cd ~/gomnom-test
curl -fsSLO https://raw.githubusercontent.com/RealNerDoe/GoMnom/canon/compose.yaml
mkdir -p volumes/gomnom
cat > .env <<'ENV'
GOMNOM_IMAGE=nerdoe/gomnom:edge
GOMNOM_PUBLIC_BASE_URL=http://localhost:8080
GOMNOM_SMTP_HOST=mailpit
GOMNOM_SMTP_PORT=1025
GOMNOM_SMTP_TLS=none
GOMNOM_SMTP_FROM=GoMnom <gomnom@localhost>
ENV
```

- `edge` is the latest development build; pin a release instead (e.g. `nerdoe/gomnom:1.0.0`) for anything you keep.
- The container runs as UID/GID 1000 and writes to `volumes/gomnom`. If your user has another ID, add `GOMNOM_UID=…` and `GOMNOM_GID=…` (see `id -u`, `id -g`).
- `GOMNOM_SIGNUP_ENABLED=true` lets people create accounts themselves.

## 2. Start

```bash
docker compose --profile dev up -d    # GoMnom plus Mailpit
docker compose logs -f gomnom         # wait for "gomnom started", then Ctrl+C
```

## 3. First account

```bash
read -rsp 'Password (12+ characters): ' pw; echo
printf '%s\n' "$pw" | docker compose exec -T gomnom /gomnom user create-owner \
  --email you@example.org --name You --household Home --password-stdin; unset pw
```

## 4. Try it

- App: <http://localhost:8080>. `localhost` counts as a secure context, so passkeys and Web Push work without HTTPS.
- Mail: <http://localhost:8025> (Mailpit) shows confirmation and invitation mails.
- Add the starter recipes, set the schedule (gear next to the household → *Settings*), and invite a second member (*Members → Invite someone*); open the link from Mailpit in a private window.

## Update and clean up

```bash
docker compose pull && docker compose --profile dev up -d   # newer image
docker compose --profile dev down                            # stop
rm -rf volumes                                               # delete the test data
```
