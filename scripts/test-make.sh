#!/usr/bin/env bash
set -uo pipefail
cd "$(dirname "$0")/.."
status=0

expect_stage_rejected() {
  local target=$1 stage=$2 out rc
  out=$(make "$target" STAGE="$stage" CDK="echo cdk-ran" 2>&1)
  rc=$?
  if [ "$rc" -eq 0 ] || ! grep -q 'must match' <<<"$out" || grep -q 'cdk-ran' <<<"$out"; then
    echo "make $target STAGE='$stage' did not stop before synth (rc=$rc): $out"
    status=1
  fi
}

for target in deploy destroy; do
  for stage in "" "Dev" "1dev" "toolongname" "de-v"; do
    expect_stage_rejected "$target" "$stage"
  done
done

valid=$(make deploy STAGE=dev CDK="echo cdk-ran" 2>&1)
if ! grep -q 'cdk-ran deploy' <<<"$valid"; then
  echo "make deploy STAGE=dev does not run cdk deploy"
  status=1
fi

[ "$status" -eq 0 ] && echo "make self-test: stage checks pass"
exit "$status"
