#!/usr/bin/env bash
# SPDX-License-Identifier: MPL-2.0
#
# Backup and restore across an upgrade: the previous release writes data
# and a backup, this build restores it, migrates on start and must serve
# the same data, including old recipe versions.
#
#   scripts/upgrade-test.sh <new image> [previous version]
#
# The previous version defaults to the newest release tag of the origin
# (release candidates included) that comes before the version under test
# (GOMNOM_VERSION_UNDER_TEST, a tag) or, for other builds, the newest one,
# and whose image is already published (ADR 0010): a tag pushed minutes ago
# has no image until its own CI run is done. Without such a release there is
# nothing to upgrade from: skipped.
set -euo pipefail
NEW=${1:?usage: upgrade-test.sh <new image> [previous version]}
REPO=docker.io/nerdoe/gomnom

# Version order with release candidates before their release (1.0.0-rc1 < 1.0.0).
semver_sort() { sed 's/-/~/' | sort -V | sed 's/~/-/'; }

# Earlier releases, newest first.
previous_releases() {
  local tags under=${GOMNOM_VERSION_UNDER_TEST:-}
  tags=$(git ls-remote --tags --refs origin 2>/dev/null | sed 's#.*refs/tags/##' |
    grep -E '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$' || true)
  if [[ $under =~ ^[0-9]+\.[0-9]+\.[0-9]+ ]]; then
    { printf '%s\n' "$tags"; echo "$under"; } | grep -v '^$' | sort -u | semver_sort |
      awk -v u="$under" '$0 == u { exit } { print }' | tac
  else
    printf '%s\n' "$tags" | grep -v '^$' | semver_sort | tac
  fi
}

# The first release whose image is published.
first_published() {
  local v
  while read -r v; do
    if docker manifest inspect "$REPO:$v" >/dev/null 2>&1; then
      echo "$v"
      return
    fi
    echo "upgrade test: $v not published yet, trying an older release" >&2
  done
}

PREV=${2:-$(previous_releases | first_published || true)}
if [ -z "$PREV" ]; then
  echo "upgrade test: no published earlier release to upgrade from, skipped"
  exit 0
fi
OLD=$REPO:$PREV # Docker Hub holds every published release
VOL=gomnom-upgrade-$$
NAME=gomnom-upgrade-$$
PORT=${UPGRADE_PORT:-18095}
EMAIL=upgrade@example.org
PASSWORD=upgrade-password-123

cleanup() { docker rm -f "$NAME" >/dev/null 2>&1 || true; docker volume rm -f "$VOL" >/dev/null 2>&1 || true; }
trap cleanup EXIT
fail() { echo "upgrade test: $*" >&2; docker logs "$NAME" 2>&1 | tail -20 >&2 || true; exit 1; }

echo "upgrade test: $OLD -> $NEW"
docker pull -q "$OLD" >/dev/null
docker pull -q busybox:1.37 >/dev/null
docker volume create "$VOL" >/dev/null
# The images run as nonroot (65532); a fresh volume belongs to root.
docker run --rm -v "$VOL":/data busybox:1.37 chown 65532:65532 /data
old() { docker run --rm -i -v "$VOL":/data -e GOMNOM_DB_PATH=/data/old/gomnom.db -e GOMNOM_ENV_FILE=/dev/null "$OLD" "$@"; }
new() { docker run --rm -i -v "$VOL":/data -e GOMNOM_DB_PATH=/data/new/gomnom.db -e GOMNOM_ENV_FILE=/dev/null "$NEW" "$@"; }

out=$(printf '%s\n' "$PASSWORD" | old user create-owner --email "$EMAIL" --name Upgrade --household Upgrade --password-stdin)
HH=$(grep -oE '[0-9a-f]{8}-[0-9a-f-]{27}' <<<"${out#*household}" | head -1)
[ -n "$HH" ] || fail "no household in: $out"
old seed --household "$HH" >/dev/null
old backup /data/backup.db >/dev/null

restored=$(new restore /data/backup.db | grep -oE 'schema version [0-9]+' | grep -oE '[0-9]+$')
docker run -d --name "$NAME" -p "127.0.0.1:$PORT:8080" -v "$VOL":/data -e GOMNOM_DB_PATH=/data/new/gomnom.db -e GOMNOM_ENV_FILE=/dev/null "$NEW" >/dev/null
for _ in $(seq 1 100); do curl -fsS "http://127.0.0.1:$PORT/readyz" >/dev/null 2>&1 && break; sleep 0.2; done
ready=$(curl -fsS "http://127.0.0.1:$PORT/readyz") || fail "not ready"
latest=$(grep -oE '"schemaVersion":[0-9]+' <<<"$ready" | cut -d: -f2)
[ -n "$restored" ] && [ "$latest" -ge "$restored" ] || fail "schema $restored not migrated: $ready"

jar=$(mktemp)
trap 'rm -f "$jar"; cleanup' EXIT
api() { curl -fsS -b "$jar" -c "$jar" -H 'Content-Type: application/json' "$@"; }
api -X POST "http://127.0.0.1:$PORT/api/v1/auth/password-login" -d "{\"email\":\"$EMAIL\",\"password\":\"$PASSWORD\"}" >/dev/null || fail "login"
recipes=$(api "http://127.0.0.1:$PORT/api/v1/households/$HH/recipes?limit=100")
count=$(grep -o '"id":"' <<<"$recipes" | wc -l)
[ "$count" -ge 33 ] || fail "expected 33 starter recipes, found $count"
rid=$(grep -oE '"id":"[0-9a-f-]{36}"' <<<"$recipes" | head -1 | cut -d'"' -f4)
api "http://127.0.0.1:$PORT/api/v1/households/$HH/recipes/$rid/versions/1" | grep -q '"title"' || fail "recipe version 1 not readable"
echo "upgrade test: ok ($PREV, schema $restored -> $latest, $count recipes, old versions readable)"
