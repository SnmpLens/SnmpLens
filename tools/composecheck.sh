#!/bin/bash
# composecheck.sh [IMAGE]: drives the server's container as the head of
# build/docker/compose.yaml tells a person to: started beside PostgreSQL, an account given, a
# backup made while it runs, and another server made of that backup. It builds the image
# unless it is given one, works in a folder and on ports of its own, and leaves nothing.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
image=${1:-snmplens-server:check}
cp "$root/build/docker/compose.yaml" "$work/"
cat > "$work/check.yaml" <<YAML
services:
  server:
    image: $image
    build: !reset null
    ports: !override ["127.0.0.1::7161", "127.0.0.1::162/udp"]
YAML
one() { docker compose --project-directory "$work" -f "$work/compose.yaml" -f "$work/check.yaml" -p snmplens-check-one "$@"; }
other() { docker compose --project-directory "$work" -f "$work/compose.yaml" -f "$work/check.yaml" -p snmplens-check-other "$@"; }
finish() {
  code=$?
  if [ $code -ne 0 ]; then one logs server | tail -n 40 || true; other logs server | tail -n 40 || true; fi
  one down -v --timeout 5 > /dev/null 2>&1 || true
  other down -v --timeout 5 > /dev/null 2>&1 || true
  if [ "$image" = snmplens-server:check ]; then docker rmi "$image" > /dev/null 2>&1 || true; fi
  rm -rf "$work"
  exit $code
}
trap finish EXIT
fail() { echo "composecheck: $*" >&2; exit 1; }

if [ $# -eq 0 ]; then docker build -t "$image" -f "$root/build/docker/Dockerfile" "$root"; fi

mkdir -m 700 "$work/secrets"
openssl rand -base64 32 > "$work/secrets/key"
openssl rand -hex 24 > "$work/secrets/database_password"
openssl rand -base64 18 > "$work/secrets/admin_password"
openssl rand -base64 24 > "$work/secrets/backup_passphrase"
chmod 444 "$work"/secrets/*

# --wait is for what docker says of its health: "server check" answered in the container.
one up -d --wait
print=$(one exec -T server snmplens server fingerprint)
echo 'correct horse battery' | one exec -T server snmplens server user add bob --role operator --password-stdin
# Read whole before it is looked in: grep -q leaves at the first match, and what is still
# writing then fails.
kept=$(one exec -T server snmplens server database)
[[ $kept == *$'\nPostgreSQL '* ]] || fail "it does not work from PostgreSQL: $kept"
one exec -T server snmplens server backup - > "$work/snmplens.backup"
[ -s "$work/snmplens.backup" ] || fail "the backup is empty"

# Stopped by docker, it ends by itself and well: killed, it would say 137.
one stop --timeout 20 server
[ "$(docker inspect "$(one ps -a -q server)" --format '{{.State.ExitCode}}')" = 0 ] || fail "it did not stop when it was told to"

other run --rm -T server restore - < "$work/snmplens.backup"
other up -d --wait
[ "$(other exec -T server snmplens server fingerprint)" = "$print" ] || fail "the server that came back shows another certificate"
people=$(other exec -T server snmplens server user list)
[[ $people =~ $'\n'bob\ +operator ]] || fail "bob has no account on the server that came back: $people"
echo "composecheck: started, backed up and come back"
