#!/bin/sh
# Writes the local configuration that compose.yaml runs bell with, once:
# bell.local.yaml, a copy of bell.yaml with a fresh database password, and
# postgres-password, the same password for PostgreSQL. An existing
# bell.local.yaml is kept; a new one stops make dev until its app is
# filled in.
set -eu

cd "$(dirname "$0")"
if [ -e bell.local.yaml ]; then
    echo "deploy/bell.local.yaml exists; keeping it"
    exit 0
fi

trap 'rm -f bell.local.yaml.tmp' EXIT
password=$(openssl rand -hex 24)
awk -v password="$password" '
/^[a-z_]+:/                                 { section = $1 }
section == "database:" && /^  password: ""/ { print "  password: " password; next }
{ print }
' bell.yaml > bell.local.yaml.tmp
printf '%s\n' "$password" > postgres-password
mv bell.local.yaml.tmp bell.local.yaml
echo "wrote deploy/bell.local.yaml and deploy/postgres-password: fill in apps and keys, then run make dev again" >&2
exit 1
