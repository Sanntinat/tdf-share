#!/usr/bin/env bash
# Runs the Postman collection with Newman.
#
#   postman/run.sh                    every folder, against the local stack
#   postman/run.sh --folder Smoke     one folder; other arguments go to newman too
#
# Environment:
#   ENVIRONMENT    which *.postman_environment.json to use (default: local)
#   BASE_URL       overrides baseUrl, e.g. https://tdf.example.org
#   WAIT_SECONDS   wait this long for the API to answer before running (default: 0)
#
# A JUnit report is written to postman/results/junit.xml.
set -euo pipefail

cd "$(dirname "$0")"

environment=${ENVIRONMENT:-local}
base_url=${BASE_URL:-}

if [ "${WAIT_SECONDS:-0}" -gt 0 ]; then
  # The backend starts last (after Keycloak, the platform and the setup
  # command), so a 401 from the API through the web app means everything is up.
  url="${base_url:-http://localhost:3000}/api/v1/me"
  deadline=$((SECONDS + WAIT_SECONDS))
  until [ "$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "$url")" = 401 ]; do
    if [ "$SECONDS" -ge "$deadline" ]; then
      echo "run.sh: $url did not answer 401 within ${WAIT_SECONDS}s" >&2
      exit 1
    fi
    sleep 5
  done
fi

if [ ! -x node_modules/.bin/newman ]; then
  npm ci --no-audit --no-fund --silent
fi

args=(
  run tdf-share.postman_collection.json
  --environment "$environment.postman_environment.json"
  --working-dir .
  --reporters cli,junit
  --reporter-junit-export results/junit.xml
)
if [ -n "$base_url" ]; then
  args+=(--env-var "baseUrl=$base_url")
fi

exec node_modules/.bin/newman "${args[@]}" "$@"
