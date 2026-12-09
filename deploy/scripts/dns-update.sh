#!/usr/bin/env bash
# Points the DuckDNS name at an IP address.
#
#   DUCKDNS_TOKEN=... deploy/scripts/dns-update.sh tdf-share.duckdns.org 203.0.113.7
#
# DuckDNS answers with a short TTL, so most clients follow within a few
# minutes. Caddy on the new host requests its certificate once the name
# resolves there.
set -euo pipefail

domain="${1:?usage: dns-update.sh <name>.duckdns.org <ip>}"
ip="${2:?usage: dns-update.sh <name>.duckdns.org <ip>}"
: "${DUCKDNS_TOKEN:?set DUCKDNS_TOKEN}"

sub="${domain%.duckdns.org}"
if [ "${sub}" = "${domain}" ] || [[ "${sub}" == *.* ]]; then
  echo "dns-update: ${domain} is not a <name>.duckdns.org domain" >&2
  exit 1
fi

# The token goes in the query string because that is DuckDNS's API; curl
# reads the URL from stdin so it never shows up in the process list.
answer="$(printf 'url = "https://www.duckdns.org/update?domains=%s&token=%s&ip=%s"\n' \
  "${sub}" "${DUCKDNS_TOKEN}" "${ip}" | curl -fsS --max-time 30 --config -)"
if [ "${answer}" != "OK" ]; then
  echo "dns-update: DuckDNS answered '${answer}'" >&2
  exit 1
fi
echo "dns-update: ${domain} -> ${ip}" >&2
