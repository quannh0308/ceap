#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
floor="${COVERAGE_FLOOR:-80}"
pkgs=$(go list ./internal/... | grep -v '/gen$' | paste -sd, -)
go test -coverpkg="$pkgs" -coverprofile=coverage.out ./...
awk -v floor="$floor" '
  NR == 1 { next }
  $1 ~ /\/gen\// { next }
  {
    stmts[$1] = $2
    if ($3 > hits[$1]) hits[$1] = $3
    if (!($1 in hits)) hits[$1] = $3
  }
  END {
    for (b in stmts) { total += stmts[b]; if (hits[b] > 0) covered += stmts[b] }
    if (total == 0) { print "coverage services/internal: no statements yet"; exit 0 }
    pct = 100 * covered / total
    printf "coverage services/internal: %.1f%% (floor %d%%)\n", pct, floor
    if (pct < floor) { print "coverage below floor"; exit 1 }
  }
' coverage.out
