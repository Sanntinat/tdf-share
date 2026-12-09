# shellcheck shell=bash
# Shared by the deploy scripts. Source it from the repository root.

# Compose project name; volumes are named <project>_<volume>.
export project=tdf-share

# compose runs docker compose with the production override. Set COMPOSE_FILE
# to use other files, for example to add a local test override.
compose() {
  if [ -n "${COMPOSE_FILE:-}" ]; then
    docker compose "$@"
  else
    docker compose -f docker-compose.yml -f deploy/prod/compose.prod.yml "$@"
  fi
}
