#!/usr/bin/env bash
# Restores a backup made by backup.sh, read from stdin, and starts the
# stack. Used to move the site between hosts and to recover from a loss.
#
#   deploy/scripts/restore.sh < backup.tar
#
# It refuses to run on a host whose KAS keys hold anything, because
# replacing them makes the files encrypted with them unreadable. Set
# FORCE=1 to overwrite anyway (for example to roll a host back).
set -euo pipefail

cd "$(dirname "$0")/../.."
# shellcheck source=deploy/scripts/lib.sh
. deploy/scripts/lib.sh

tmp="$(mktemp -d)"
trap 'rm -r -- "${tmp:?}"' EXIT

tar -C "${tmp}" -xf -
for f in manifest.txt postgres.sql opentdf-keys.tar.gz tdf-share-files.tar.gz; do
  test -s "${tmp}/${f}" || { echo "restore: ${f} missing from the backup" >&2; exit 1; }
done
echo "restore: backup from" >&2
sed 's/^/  /' "${tmp}/manifest.txt" >&2

keys_in_use() {
  docker volume inspect "${project}_opentdf-keys" >/dev/null 2>&1 &&
    [ -n "$(docker run --rm -v "${project}_opentdf-keys:/v:ro" alpine:3.23 ls -A /v)" ]
}
if keys_in_use && [ "${FORCE:-0}" != 1 ]; then
  echo "restore: this host already has KAS keys; set FORCE=1 to replace them" >&2
  exit 1
fi

# Nothing may hold a database connection while the dump drops and recreates
# the databases.
compose stop
deploy/scripts/up.sh db
compose exec -T opentdf-db psql -q -U postgres -d postgres <"${tmp}/postgres.sql" >/dev/null 2>"${tmp}/psql.log" || true
# The dump tries to drop and recreate the role it connects as; that one
# error is expected. Anything else is not.
if grep -v 'current user cannot be dropped\|role "postgres" already exists' "${tmp}/psql.log" | grep ERROR >/dev/null; then
  echo "restore: Postgres reported errors:" >&2
  grep ERROR "${tmp}/psql.log" >&2
  exit 1
fi

for vol in opentdf-keys tdf-share-files; do
  docker volume create "${project}_${vol}" >/dev/null
  docker run --rm -i -v "${project}_${vol}:/v" alpine:3.23 \
    sh -c 'find /v -mindepth 1 -maxdepth 1 -exec rm -r -- {} + && tar -C /v -xzf -' <"${tmp}/${vol}.tar.gz"
done
# The backend runs as uid 65532 and must be able to write its files.
docker run --rm -v "${project}_tdf-share-files:/v" alpine:3.23 chown -R 65532:65532 /v

deploy/scripts/up.sh all
echo "restore: done" >&2
