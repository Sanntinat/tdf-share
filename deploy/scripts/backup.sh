#!/usr/bin/env bash
# Writes a full backup of a running stack to stdout as a tar archive:
#
#   postgres.sql          every database (OpenTDF policy and Keycloak)
#   opentdf-keys.tar.gz   the KAS private keys
#   tdf-share-files.tar.gz  encrypted files and the catalog
#   manifest.txt          when, where and which versions
#
#   deploy/scripts/backup.sh > backup.tar
#
# The archive holds the KAS private keys: anyone with it can open every
# file. The backup workflow encrypts it before it leaves the runner.
set -euo pipefail

cd "$(dirname "$0")/../.."
# shellcheck source=deploy/scripts/lib.sh
. deploy/scripts/lib.sh

tmp="$(mktemp -d)"
trap 'rm -r -- "${tmp:?}"' EXIT

compose exec -T opentdf-db pg_dumpall -U postgres --clean --if-exists >"${tmp}/postgres.sql"

for vol in opentdf-keys tdf-share-files; do
  docker run --rm -v "${project}_${vol}:/v:ro" alpine:3.23 tar -C /v -czf - . >"${tmp}/${vol}.tar.gz"
done

{
  echo "created=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "host=$(hostname)"
  grep -E '^(DOMAIN|TDF_SHARE_VERSION|OPENTDF_VERSION|KEYCLOAK_VERSION)=' .env || true
} >"${tmp}/manifest.txt"

echo "backup: $(du -sh "${tmp}" | cut -f1) from $(hostname)" >&2
tar -C "${tmp}" -cf - .
