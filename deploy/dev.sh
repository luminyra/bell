#!/bin/sh
# Writes the local configuration that compose.yaml runs bell with, once:
# bell.local.toml, a copy of bell.toml with a fresh database password, and
# postgres-password, the same password for PostgreSQL. An existing
# bell.local.toml is kept; a new one stops make dev until its app is
# filled in.
set -eu

cd "$(dirname "$0")"
if [ -e bell.local.toml ]; then
    echo "deploy/bell.local.toml exists; keeping it"
    exit 0
fi

trap 'rm -f bell.local.toml.tmp' EXIT
password=$(openssl rand -hex 24)
awk -v password="$password" '
/^\[/                                       { section = $1 }
section == "[database]" && /^password = ""/ { print "password = \"" password "\""; next }
{ print }
' bell.toml > bell.local.toml.tmp
printf '%s\n' "$password" > postgres-password
mv bell.local.toml.tmp bell.local.toml
echo "wrote deploy/bell.local.toml and deploy/postgres-password: fill in apps and keys, then run make dev again" >&2
exit 1
