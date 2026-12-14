#!/usr/bin/env bash
set -euo pipefail

limit=${CEAP_MAX_FILE_BYTES:-2000000}
cd "$(git rev-parse --show-toplevel)"

large=$(git ls-files -z | xargs -0 stat -c '%s %n' 2>/dev/null | awk -v l="$limit" '$1 > l')
binaries=$(git ls-files -z | xargs -0 file --mime-type 2>/dev/null \
  | awk -F': *' '$2 ~ /application\/x-(executable|sharedlib|pie-executable|mach-binary)/ {print $1}')

if [[ -n "$large" || -n "$binaries" ]]; then
  [[ -n "$large" ]] && printf 'Tracked files over %s bytes:\n%s\n' "$limit" "$large"
  [[ -n "$binaries" ]] && printf 'Tracked compiled binaries:\n%s\n' "$binaries"
  exit 1
fi
echo "files ok: none over $limit bytes, no compiled binaries"
