#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
spec=../api/openapi.yaml
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
status=0
for dir in internal/api/gen internal/client/gen; do
  out=$(awk '/^output:/ {print $2}' "$dir/oapi-codegen.yaml")
  sed "s|^output:.*|output: $tmp/$out|" "$dir/oapi-codegen.yaml" >"$tmp/config.yaml"
  go tool oapi-codegen -config "$tmp/config.yaml" "$spec"
  if ! diff -q "$tmp/$out" "$dir/$out" >/dev/null; then
    echo "$dir/$out is stale: run make generate"
    status=1
  fi
done
[ "$status" -eq 0 ] && echo "generated code matches api/openapi.yaml"
exit "$status"
