#!/bin/sh
# Writes the runtime config read by the web app (see src/config.ts).
# Values are JSON-encoded so quotes in a URL can't break the script.
set -eu

json() { printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g'; }

cat > /usr/share/nginx/html/config.js <<CONFIG
window.__TDF_SHARE__ = {
  apiUrl: "$(json "${API_URL:-}")",
  oidcAuthority: "$(json "${OIDC_AUTHORITY:-http://localhost:8888/auth/realms/opentdf}")",
  oidcClientId: "$(json "${OIDC_CLIENT_ID:-tdf-share-web}")",
}
CONFIG

# Content-Security-Policy. The app only loads its own files; it talks to its
# API and to the identity provider, whose origin comes from the same
# variables as the config above. nginx includes this file in every response.
origin() { printf '%s' "$1" | sed -E 's#^([a-zA-Z][a-zA-Z0-9+.-]*://[^/?#]+).*#\1#'; }
auth_origin="$(origin "${OIDC_AUTHORITY:-http://localhost:8888/auth/realms/opentdf}")"
api_origin=""
if [ -n "${API_URL:-}" ]; then api_origin=" $(origin "$API_URL")"; fi
for o in "$auth_origin" $api_origin; do
  case "$o" in
    *[!A-Za-z0-9.:/+-]*) echo "refusing to put $o in the Content-Security-Policy" >&2; exit 1 ;;
  esac
done

csp="default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'"
csp="$csp; connect-src 'self' $auth_origin$api_origin; frame-src $auth_origin; form-action 'self' $auth_origin"
csp="$csp; frame-ancestors 'none'; base-uri 'self'; object-src 'none'"
printf 'add_header Content-Security-Policy "%s" always;\n' "$csp" > /etc/nginx/csp.inc
