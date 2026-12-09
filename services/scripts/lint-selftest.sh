#!/usr/bin/env bash
set -uo pipefail
cd "$(dirname "$0")/.."
status=0
for dir in testdata/lint/*/; do
  linter=$(basename "$dir")
  out=$(golangci-lint run --exclude-dirs-use-default=false --uniq-by-line=false "./${dir}..." 2>&1)
  if ! grep -q "(${linter})" <<<"$out"; then
    echo "lint self-test: ${linter} did not trip on ${dir}"
    echo "$out"
    status=1
  fi
done
[ "$status" -eq 0 ] && echo "lint self-test: every Go rule trips"
exit "$status"
