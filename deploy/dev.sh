#!/bin/sh
# Writes the local configuration that compose.yaml runs lark with, once:
# lark.local.toml, a copy of lark.toml with a fresh database password, and
# postgres-password, the same password for PostgreSQL. An existing
# lark.local.toml is kept; a new one stops make dev until its app is
# filled in.
set -eu

cd "$(dirname "$0")"
if [ -e lark.local.toml ]; then
    echo "deploy/lark.local.toml exists; keeping it"
    exit 0
fi

trap 'rm -f lark.local.toml.tmp' EXIT
password=$(openssl rand -hex 24)
awk -v password="$password" '
/^\[/                                       { section = $1 }
section == "[database]" && /^password = ""/ { print "password = \"" password "\""; next }
{ print }
' lark.toml > lark.local.toml.tmp
printf '%s\n' "$password" > postgres-password
mv lark.local.toml.tmp lark.local.toml
echo "wrote deploy/lark.local.toml and deploy/postgres-password: fill in apps, then run make dev again" >&2
exit 1
