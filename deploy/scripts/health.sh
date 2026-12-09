#!/usr/bin/env bash
# Checks the stack from inside the host, through the Caddy container, so it
# works before DNS points here and before Caddy has a certificate. The
# switch workflow runs it on the target host before it moves DNS.
#
#   deploy/scripts/health.sh [timeout-seconds]
set -euo pipefail

cd "$(dirname "$0")/../.."
# shellcheck source=deploy/scripts/lib.sh
. deploy/scripts/lib.sh

deadline=$((SECONDS + ${1:-300}))
checks=(
  "web http://web:8080/"
  "backend http://backend:8081/healthz"
  "opentdf http://opentdf:8080/healthz"
  "keycloak http://keycloak:8888/auth/realms/opentdf"
)

for check in "${checks[@]}"; do
  read -r name url <<<"$check"
  until compose exec -T caddy wget -q -O /dev/null -T 5 "$url" 2>/dev/null; do
    if [ "$SECONDS" -ge "$deadline" ]; then
      echo "health: $name is not answering at $url" >&2
      compose ps --format '{{.Name}}\t{{.Status}}' >&2
      exit 1
    fi
    sleep 5
  done
  echo "health: $name ok"
done
