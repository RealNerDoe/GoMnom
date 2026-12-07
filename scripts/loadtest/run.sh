#!/usr/bin/env bash
# SPDX-License-Identifier: MPL-2.0
#
# Load test against an image under a Raspberry-Pi-like budget:
#
#   scripts/loadtest/run.sh <image> [cpus] [memory] [virtual users]
#
# Defaults: 1 CPU, 1 GiB, 20 virtual users. On a real Pi run the image
# there and point BASE_URL at it instead (see docs/en/operations.md).
set -euo pipefail
IMAGE=${1:?usage: run.sh <image> [cpus] [memory] [vus]}
CPUS=${2:-1}; MEM=${3:-1g}; VUS=${4:-20}
NAME=gomnom-load-$$; PORT=${LOAD_PORT:-18096}
BASE=http://127.0.0.1:$PORT
EMAIL=load@example.org; PASSWORD=load-test-password
DIR=$(cd "$(dirname "$0")" && pwd)

cleanup() { docker rm -f "$NAME" >/dev/null 2>&1 || true; rm -f "${jar:-}"; }
trap cleanup EXIT
docker run -d --name "$NAME" --cpus "$CPUS" --memory "$MEM" -p "127.0.0.1:$PORT:8080" --tmpfs /data:uid=65532 \
  -e GOMNOM_DB_PATH=/data/gomnom.db -e GOMNOM_ENV_FILE=/dev/null -e GOMNOM_LOG_LEVEL=warn "$IMAGE" >/dev/null
for _ in $(seq 1 100); do curl -fsS "$BASE/readyz" >/dev/null 2>&1 && break; sleep 0.2; done
out=$(printf '%s\n' "$PASSWORD" | docker exec -i "$NAME" /gomnom user create-owner --email "$EMAIL" --name Load --household Load --password-stdin)
HH=$(grep -oE '[0-9a-f]{8}-[0-9a-f-]{27}' <<<"${out#*household}" | head -1)
docker exec "$NAME" /gomnom seed --household "$HH" >/dev/null

jar=$(mktemp)
api() { curl -fsS -b "$jar" -c "$jar" -H 'Content-Type: application/json' -H "X-CSRF-Token: ${CSRF:-}" "$@"; }
CSRF=$(api -X POST "$BASE/api/v1/auth/password-login" -d "{\"email\":\"$EMAIL\",\"password\":\"$PASSWORD\"}" | grep -oE '"csrfToken":"[^"]+"' | cut -d'"' -f4)
# A vote that is open now, decided by one voter: a published plan and a shopping list.
profile=$(api "$BASE/api/v1/households/$HH" | python3 -c 'import json,sys; p=json.load(sys.stdin)["profile"]; p["schedule"]={"generationDeadline":{"daysBefore":14,"time":"00:00"},"votingOpens":{"daysBefore":14,"time":"00:01"},"votingCloses":{"daysBefore":1,"time":"22:00"},"finalization":{"daysBefore":1,"time":"23:00"}}; print(json.dumps({"profile":p}))')
api -X PATCH -H 'If-Match: *' "$BASE/api/v1/households/$HH" -d "$profile" >/dev/null
for _ in $(seq 1 20); do cycle=$(api "$BASE/api/v1/households/$HH/cycles/current"); grep -q '"status":"voting"' <<<"$cycle" && break; sleep 0.5; done
WEEK=$(grep -oE '"week":"[0-9]{4}-W[0-9]{2}"' <<<"$cycle" | head -1 | cut -d'"' -f4)
votes=$(python3 -c 'import json,sys; c=json.load(sys.stdin); print(json.dumps({"votes":{p["id"]:"like" for p in c["proposals"]}}))' <<<"$cycle")
api -X PUT "$BASE/api/v1/households/$HH/cycles/$WEEK/votes" -d "$votes" >/dev/null
api -X PUT "$BASE/api/v1/households/$HH/cycles/$WEEK/submitted" -d '{"done":true}' >/dev/null
for _ in $(seq 1 40); do api "$BASE/api/v1/households/$HH/shopping/$WEEK" >/dev/null 2>&1 && break; sleep 0.5; done
COOKIE=$(awk '$6 ~ /gomnom_session/ {print $6"="$7}' "$jar")

echo "load test: $IMAGE with $CPUS CPU, $MEM, $VUS virtual users"
docker run --rm --network host -i -e BASE_URL="$BASE" -e HOUSEHOLD="$HH" -e WEEK="$WEEK" -e COOKIE="$COOKIE" -e CSRF="$CSRF" -e VUS="$VUS" \
  -v "$DIR":/scripts:ro grafana/k6:1.4.2 run --quiet /scripts/gomnom.js
echo "memory: $(docker stats --no-stream --format '{{.MemUsage}}' "$NAME")"
