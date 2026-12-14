#!/bin/sh
# Writes the local configuration that compose.yaml runs lark with, once:
# lark.local.yaml, a copy of lark.yaml with a fresh database password, and
# postgres-password, the same password for PostgreSQL. An existing
# lark.local.yaml is kept; a new one stops make dev until its app is
# filled in.
set -eu

cd "$(dirname "$0")"
if [ -e lark.local.yaml ]; then
    echo "deploy/lark.local.yaml exists; keeping it"
    exit 0
fi

trap 'rm -f lark.local.yaml.tmp' EXIT
password=$(openssl rand -hex 24)
awk -v password="$password" '
/^[a-z_]+:/                                 { section = $1 }
section == "database:" && /^  password: ""/ { print "  password: " password; next }
{ print }
' lark.yaml > lark.local.yaml.tmp
printf '%s\n' "$password" > postgres-password
mv lark.local.yaml.tmp lark.local.yaml
echo "wrote deploy/lark.local.yaml and deploy/postgres-password: fill in apps, then run make dev again" >&2
exit 1
