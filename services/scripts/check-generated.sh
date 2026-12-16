#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
spec=../api/openapi.yaml
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
status=0
for dir in internal/platform/api/gen internal/platform/client/gen; do
  out=$(awk '/^output:/ {print $2}' "$dir/oapi-codegen.yaml")
  sed "s|^output:.*|output: $tmp/$out|" "$dir/oapi-codegen.yaml" >"$tmp/config.yaml"
  go tool oapi-codegen -config "$tmp/config.yaml" "$spec"
  if ! diff -q "$tmp/$out" "$dir/$out" >/dev/null; then
    echo "$dir/$out is stale: run make generate"
    status=1
  fi
done
go run ./internal/platform/mcp/gen "$spec" "$tmp/tools_gen.go"
if ! diff -q "$tmp/tools_gen.go" internal/platform/mcp/tools_gen.go >/dev/null; then
  echo "internal/platform/mcp/tools_gen.go is stale: run make generate"
  status=1
fi
go run ./internal/platform/access/gen "$spec" "$tmp"
for f in table_gen.go guard_gen.go; do
  if ! diff -q "$tmp/$f" "internal/platform/access/$f" >/dev/null; then
    echo "internal/platform/access/$f is stale: run make generate"
    status=1
  fi
done
[ "$status" -eq 0 ] && echo "generated code matches api/openapi.yaml"
exit "$status"
