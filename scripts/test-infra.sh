#!/bin/bash
# test-infra.sh: the infra jest tests and the example-stage synth, each in a temp folder that is removed on every exit
# path, failing when either step fails or when a cdk.out* folder is left behind. RUN is the tool prefix make passes.
set -u
cd "$(git rev-parse --show-toplevel)/infra" || exit 2
run=${RUN:-}
tmp=$(mktemp -d)
out=$(mktemp -d)
trap 'rm -rf "$tmp" "$out"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
had_out=$([ -e cdk.out ] && echo yes || echo no)

TMPDIR=$tmp $run npx jest --maxWorkers=2
jest_rc=$?
TMPDIR=$tmp $run npx cdk synth -q -c stage=example -o "$out" > /dev/null
synth_rc=$?

left=$(find "$tmp" -mindepth 1 -maxdepth 2 -name 'cdk.out*' -print -quit)
if [ "$had_out" = no ] && [ -e cdk.out ]; then
  left="${left:+$left }infra/cdk.out"
fi
if [ -n "$left" ]; then
  echo "infra tests left synth folders behind: $left" >&2
fi
if [ "$jest_rc" -ne 0 ]; then
  exit "$jest_rc"
fi
if [ "$synth_rc" -ne 0 ]; then
  exit "$synth_rc"
fi
[ -z "$left" ]
