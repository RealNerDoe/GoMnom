#!/usr/bin/env bash
# SPDX-License-Identifier: MPL-2.0
#
# Runs the Playwright suite against two containers of the built image: one
# with the PWA and one headless. Needs only Docker.
#
#   IMAGE=gomnom:dev ./scripts/e2e.sh
set -euo pipefail

IMAGE=${IMAGE:-gomnom:dev}
PLAYWRIGHT_IMAGE=${PLAYWRIGHT_IMAGE:-mcr.microsoft.com/playwright:v1.65.2-noble}
ROOT=$(cd "$(dirname "$0")/.." && pwd)
UI=gomnom-e2e-ui
HEADLESS=gomnom-e2e-headless
MAILPIT=gomnom-e2e-mailpit
NETWORK=gomnom-e2e
MAILPIT_IMAGE=${MAILPIT_IMAGE:-axllent/mailpit:v1.34.1}

cleanup() {
  docker rm -f "$UI" "$HEADLESS" "$MAILPIT" >/dev/null 2>&1 || true
  docker network rm "$NETWORK" >/dev/null 2>&1 || true
}
trap cleanup EXIT
cleanup

# Same setup as CI (.github/workflows/ci.yml): a Mailpit of its own catches
# the e-mail, the tests read it through its API on port 18025.
docker network create "$NETWORK" >/dev/null
docker run -d --name "$MAILPIT" --network "$NETWORK" -p 127.0.0.1:18025:8025 "$MAILPIT_IMAGE" >/dev/null
# The e2e user opens a household per test: no household quota. Links in
# e-mails come only from the public URL.
docker run -d --name "$UI" --network "$NETWORK" -p 127.0.0.1:18080:8080 --tmpfs /data:uid=65532 \
  -e GOMNOM_QUOTA_HOUSEHOLDS_PER_USER=0 -e GOMNOM_PUBLIC_BASE_URL=http://localhost:18080 \
  -e GOMNOM_SMTP_HOST="$MAILPIT" -e GOMNOM_SMTP_PORT=1025 -e GOMNOM_SMTP_TLS=none -e "GOMNOM_SMTP_FROM=GoMnom <gomnom@localhost>" \
  "$IMAGE" >/dev/null
docker run -d --name "$HEADLESS" -p 127.0.0.1:18081:8080 --tmpfs /data:uid=65532 -e GOMNOM_UI_ENABLED=false "$IMAGE" >/dev/null

for port in 18080 18081; do
  for _ in $(seq 1 50); do
    curl -fsS "http://127.0.0.1:$port/readyz" >/dev/null 2>&1 && break
    sleep 0.2
  done
  curl -fsS "http://127.0.0.1:$port/readyz" >/dev/null || { docker logs "$UI"; docker logs "$HEADLESS"; exit 1; }
done

# Account used by the browser tests (the instance has no public sign-up).
printf '%s\n' "${E2E_PASSWORD:-e2e-password-123}" | docker exec -i "$UI" /gomnom user create-owner \
  --email "${E2E_EMAIL:-e2e@example.org}" --name E2E --household "E2E" --password-stdin

# node_modules of the host were installed for Alpine (musl); install a
# separate copy for the glibc-based Playwright image in a named volume.
docker volume create gomnom-e2e-node-modules >/dev/null
docker run --rm -v gomnom-e2e-node-modules:/m alpine:3 chown "$(id -u):$(id -g)" /m
docker run --rm --network host --ipc host -u "$(id -u):$(id -g)" -e HOME=/tmp -e CI="${CI:-}" \
  -e E2E_MAILPIT_URL=http://127.0.0.1:18025 \
  -e npm_config_cache=/src/.cache/npm \
  -v "$ROOT":/src -v gomnom-e2e-node-modules:/src/web/node_modules -w /src/web \
  "$PLAYWRIGHT_IMAGE" sh -c 'npm ci --no-audit --no-fund >/dev/null && npx playwright test'
