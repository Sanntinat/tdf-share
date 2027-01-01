#!/usr/bin/env bash
# Steps the deploy, switch and backup workflows share. They also work from a
# laptop with the same environment variables, which helps when a run fails.
#
#   ci.sh target <active|aws|oci>   resolve a host; prints name=, ip=, live=, up= lines
#   ci.sh push <ip>                 copy the deploy files and .env to a host
#   ci.sh run <ip> <command...>     run a command in /opt/tdf-share on a host
#   ci.sh wait-ssh <ip>             wait until a host that just booted accepts SSH
#   ci.sh wait-public               wait until https://$DOMAIN answers from $EXPECT_IP
#
# Environment: DOMAIN, AWS_HOST, OCI_HOST, and PROD_ENV for push.
set -euo pipefail

dir=/opt/tdf-share
ssh_opts=(-o BatchMode=yes -o ConnectTimeout=15 -o ServerAliveInterval=30)

# Asks a public resolver, so a fresh DNS change shows up without waiting
# for the runner's cache.
resolve() {
  if command -v dig >/dev/null; then
    dig +short @1.1.1.1 "$DOMAIN" A | tail -n1
  else
    getent ahostsv4 "$DOMAIN" | awk 'NR == 1 { print $1 }'
  fi
}

case "${1:-}" in
  target)
    current=$(resolve)
    case "${2:-active}" in
      aws) name=aws ip=${AWS_HOST:?} ;;
      oci) name=oci ip=${OCI_HOST:?} ;;
      active)
        if [ -n "${AWS_HOST:-}" ] && [ "$current" = "$AWS_HOST" ]; then
          name=aws ip=$AWS_HOST
        elif [ -n "${OCI_HOST:-}" ] && [ "$current" = "$OCI_HOST" ]; then
          name=oci ip=$OCI_HOST
        else
          echo "ci: $DOMAIN resolves to '$current', which is neither AWS_HOST nor OCI_HOST" >&2
          exit 1
        fi
        ;;
      *) echo "ci: unknown target $2" >&2; exit 2 ;;
    esac
    live=false
    if [ "$ip" = "$current" ]; then live=true; fi
    # A demo host can be turned off between uses (Demo power workflow).
    # Callers skip a host that does not answer instead of failing.
    up=false
    if ssh "${ssh_opts[@]}" -o ConnectTimeout=10 "deploy@$ip" true 2>/dev/null; then up=true; fi
    printf 'name=%s\nip=%s\nlive=%s\nup=%s\n' "$name" "$ip" "$live" "$up"
    ;;
  push)
    ip=${2:?ip}
    : "${PROD_ENV:?PROD_ENV is empty}"
    rsync -az --delete --rsh "ssh ${ssh_opts[*]}" \
      --exclude=/deploy/terraform/ \
      --include=/docker-compose.yml --include=/deploy/ --include='/deploy/**' --exclude='*' \
      ./ "deploy@$ip:$dir/"
    # shellcheck disable=SC2029 # $dir is meant to expand here.
    printf '%s\n' "$PROD_ENV" | ssh "${ssh_opts[@]}" "deploy@$ip" "umask 077 && cat > $dir/.env"
    ;;
  run)
    ip=${2:?ip}
    shift 2
    # The command is ours (from the workflow files), never user input.
    # shellcheck disable=SC2029
    ssh "${ssh_opts[@]}" "deploy@$ip" "cd $dir && $*"
    ;;
  wait-ssh)
    ip=${2:?ip}
    for _ in $(seq 40); do
      if ssh "${ssh_opts[@]}" -o ConnectTimeout=5 "deploy@$ip" true 2>/dev/null; then exit 0; fi
      sleep 5
    done
    echo "ci: $ip did not answer SSH" >&2
    exit 1
    ;;
  wait-public)
    : "${EXPECT_IP:?}"
    for _ in $(seq 60); do
      if [ "$(resolve)" = "$EXPECT_IP" ] &&
        curl -fsS -o /dev/null --max-time 10 --resolve "$DOMAIN:443:$EXPECT_IP" "https://$DOMAIN/" &&
        curl -fsS -o /dev/null --max-time 10 --resolve "$DOMAIN:443:$EXPECT_IP" "https://$DOMAIN/.well-known/opentdf-configuration"; then
        echo "ci: https://$DOMAIN is up on $EXPECT_IP"
        exit 0
      fi
      sleep 10
    done
    echo "ci: https://$DOMAIN did not come up on $EXPECT_IP" >&2
    exit 1
    ;;
  *)
    sed -n '2,10p' "$0" >&2
    exit 2
    ;;
esac
