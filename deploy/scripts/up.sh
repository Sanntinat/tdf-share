#!/usr/bin/env bash
# Starts or updates the production stack. Runs on the host, from the
# directory the deploy workflow copies the repository files to.
#
#   deploy/scripts/up.sh            pull images and start everything
#   deploy/scripts/up.sh db         start only Postgres (used by restore)
#   deploy/scripts/up.sh pull       pull images only (a host that is not live)
#   deploy/scripts/up.sh stop [svc] stop services, keeping their data
#   deploy/scripts/up.sh start [svc] start stopped services again
#
# PULL=0 skips the pull and uses the images already on the host.
set -euo pipefail

cd "$(dirname "$0")/../.."
test -f .env || { echo ".env is missing in $(pwd)" >&2; exit 1; }

# shellcheck source=deploy/scripts/lib.sh
. deploy/scripts/lib.sh

case "${1:-all}" in
  db)
    compose up -d --wait opentdf-db
    ;;
  all)
    if [ "${PULL:-1}" != 0 ]; then
      compose pull --quiet --ignore-buildable
    fi
    compose up -d --remove-orphans --no-build
    # Old image layers add up quickly on a 30 GB disk.
    docker image prune -f >/dev/null
    compose ps --format '{{.Name}}\t{{.Status}}'
    ;;
  pull)
    compose pull --quiet --ignore-buildable
    ;;
  stop | start)
    compose "$@"
    ;;
  *)
    echo "usage: up.sh [all|db|pull|stop|start]" >&2
    exit 2
    ;;
esac
