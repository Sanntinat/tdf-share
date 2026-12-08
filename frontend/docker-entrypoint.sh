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
  attributeNamespace: "$(json "${ATTRIBUTE_NAMESPACE:-tdf-share.local}")",
}
CONFIG
