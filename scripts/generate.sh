#!/bin/sh
# Generates Go, gRPC and trans bindings for every proto package under
# api/proto/lark into api/gen/go, and the descriptor set with their comments
# into internal/port/mcp.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"
go_bin=${1:-go}
buf_bin=${2:-buf}
case "$go_bin" in
    */*) export PATH="$(dirname -- "$go_bin"):$PATH" ;;
esac
export GOWORK=${GOWORK:-off}

# The BSR does not host trans. Use the published module unless the caller
# selects a Go workspace for local development.
trans_module=github.com/luminyra/trans/proto
trans_version=v0.3.2

stage=$(mktemp -d)
trap 'find "$stage" -depth -delete' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir -p "$stage/proto/trans/v1"
cp api/buf.yaml api/buf.lock api/buf.gen.yaml "$stage/"
(cd api/proto && find lark -name '*.proto' -exec sh -c 'mkdir -p "$1/proto/$(dirname "$2")" && cp "$2" "$1/proto/$2"' _ "$stage" {} \;)
if [ "$GOWORK" = off ]; then
    "$go_bin" mod download "$trans_module@$trans_version"
    cache=$("$go_bin" env GOMODCACHE)
    trans_dir="$cache/$trans_module@$trans_version/trans/v1"
else
    trans_dir=$("$go_bin" list -f '{{.Dir}}' "$trans_module/trans/v1")
    generator="$stage/protoc-gen-go-trans"
    "$go_bin" build -o "$generator" "$trans_module/cmd/protoc-gen-go-trans"
    sed "s|\[go, run, \"$trans_module/cmd/protoc-gen-go-trans@$trans_version\"\]|[\"$generator\"]|" \
        api/buf.gen.yaml > "$stage/buf.gen.yaml"
fi
cp "$trans_dir/access.proto" "$trans_dir/binding.proto" "$stage/proto/trans/v1/"

(
    cd "$stage"
    "$buf_bin" lint --path proto/lark
    "$buf_bin" generate --path proto/lark
    "$buf_bin" build --as-file-descriptor-set --exclude-imports --path proto/lark -o comments.binpb
)
rm -rf api/gen/go/lark
(cd "$stage/gen/go" && find lark -name '*.pb.go' -exec sh -c 'mkdir -p "$1/$(dirname "$2")" && cp "$2" "$1/$2"' _ "$root/api/gen/go" {} \;)
cp "$stage/comments.binpb" internal/port/mcp/comments.binpb
