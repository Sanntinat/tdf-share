#!/usr/bin/env bash
# Prints a production .env with fresh random secrets.
#
#   deploy/scripts/new-env.sh tdf-share.duckdns.org > .env.prod
set -euo pipefail

domain="${1:?usage: new-env.sh <domain>}"
here="$(cd "$(dirname "$0")" && pwd)"

secret() { openssl rand -hex 24; }

sed \
  -e "s|^DOMAIN=.*|DOMAIN=${domain}|" \
  -e "s|^OPENTDF_DB_PASSWORD=.*|OPENTDF_DB_PASSWORD=$(secret)|" \
  -e "s|^TDF_SHARE_DB_PASSWORD=.*|TDF_SHARE_DB_PASSWORD=$(secret)|" \
  -e "s|^KEYCLOAK_ADMIN_PASSWORD=.*|KEYCLOAK_ADMIN_PASSWORD=$(secret)|" \
  -e "s|^OPENTDF_CLIENT_SECRET=.*|OPENTDF_CLIENT_SECRET=$(secret)|" \
  -e "s|^TDF_SHARE_SETUP_SECRET=.*|TDF_SHARE_SETUP_SECRET=$(secret)|" \
  -e "s|^DEMO_PASSWORD=.*|DEMO_PASSWORD=$(openssl rand -base64 12 | tr -d '/+=')|" \
  "${here}/../prod/env.example"
