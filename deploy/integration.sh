#!/bin/sh
# Runs the tests tagged integration, with the race detector, against a
# disposable PostgreSQL. The end-to-end tests embed their own NATS server.
set -eu

cd "$(dirname "$0")/.."

go_bin=${1:-go}
if [ "$#" -gt 0 ]; then shift; fi
project=lark-integration-$(openssl rand -hex 6)
export GOWORK=${GOWORK:-off}

# A throwaway database password, given to Compose's PostgreSQL through an
# override of its secret, so the developer's deploy/postgres-password is
# neither needed nor touched.
scratch=$(mktemp -d)
password=$(openssl rand -hex 24)
printf '%s\n' "$password" > "$scratch/postgres-password"
chmod 644 "$scratch/postgres-password"
cat > "$scratch/compose.yaml" <<YAML
secrets:
  postgres_password:
    file: $scratch/postgres-password
YAML

compose() {
    docker compose --project-name "$project" --file deploy/compose.yaml --file "$scratch/compose.yaml" "$@"
}
cleanup() {
    compose down --volumes --remove-orphans
    rm -rf "$scratch"
}

trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

compose up --wait postgres
database=$(compose port postgres 5432)
LARK_TEST_DATABASE_URL="postgres://lark:$password@$database/lark?sslmode=disable"
export LARK_TEST_DATABASE_URL

"$go_bin" test -race -count=1 -parallel=4 -tags=integration "$@" ./...
