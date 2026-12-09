#!/bin/sh
# Renders the platform config and the Keycloak realm for DOMAIN, with the
# secrets from .env. Runs inside the prod-config container at every start.
set -eu

for v in DOMAIN OPENTDF_CLIENT_SECRET TDF_SHARE_SETUP_SECRET DEMO_PASSWORD; do
  eval "value=\${$v:-}"
  if [ -z "$value" ]; then
    echo "$v is not set in .env" >&2
    exit 1
  fi
done

# Escapes a value for the replacement side of a sed s||| command.
esc() { printf '%s' "$1" | sed 's/[\\/&|]/\\&/g'; }

render() {
  sed -e "s|@DOMAIN@|$(esc "$DOMAIN")|g" \
    -e "s|@CLIENT_SECRET@|$(esc "$OPENTDF_CLIENT_SECRET")|g" \
    -e "s|@SETUP_SECRET@|$(esc "$TDF_SHARE_SETUP_SECRET")|g" \
    -e "s|@DEMO_PASSWORD@|$(esc "$DEMO_PASSWORD")|g" "$1" >"$2"
  chmod 644 "$2"
}

render /templates/opentdf.yaml /config/opentdf.yaml
render /templates/keycloak_data.yaml /config/keycloak_data.yaml
echo "config rendered for $DOMAIN"
