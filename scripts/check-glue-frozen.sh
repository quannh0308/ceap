#!/usr/bin/env bash
# Milestone 51 keeps today's Glue path exactly as it is: these files may not change from the milestone's base commit.
# It prints the diff and fails when any of them changed, in a commit or in the working tree.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

base=${CEAP_GLUE_FROZEN_BASE:-3b3e00a9}
frozen=(
  jobs/src/ceap_jobs/brain/outcome.py
  jobs/src/ceap_jobs/brain/generic.py
  jobs/src/ceap_jobs/learn.py
  jobs/src/ceap_jobs/trust/bins.py
  jobs/src/ceap_jobs/trust/curves.py
  jobs/src/ceap_jobs/blocks/train.py
  jobs/src/ceap_jobs/blocks/rank.py
  jobs/src/ceap_jobs/blocks/segment.py
  jobs/src/ceap_jobs/blocks/forecast.py
  jobs/src/ceap_jobs/score
  services/internal/models/registry
  services/cmd/scorer
)

if ! git cat-file -e "$base^{commit}" 2>/dev/null; then
  echo "the milestone 51 base $base is not in this clone; fetch it first" >&2
  exit 2
fi
changed=$(git diff --stat "$base" -- "${frozen[@]}"; git ls-files --others --exclude-standard -- "${frozen[@]}")
if [[ -n "$changed" ]]; then
  echo "Frozen Glue path files changed since $base:"
  echo "$changed"
  git diff "$base" -- "${frozen[@]}"
  exit 1
fi
echo "glue path frozen: no change to ${#frozen[@]} paths since $base"
