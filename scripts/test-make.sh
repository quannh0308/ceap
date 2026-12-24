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

for target in deploy destroy admin login smoke data load-run org-move org-models; do
  for stage in "" "Dev" "1dev" "toolongname" "de-v"; do
    expect_stage_rejected "$target" "$stage"
  done
done

for script in scripts/gameday/*.sh; do
  [ "$(basename "$script")" = lib.sh ] && continue
  for args in "prod start" "staging undo" "dev drop" ""; do
    out=$(PATH=/nonexistent/aws-stub:/usr/bin:/bin bash "$script" $args 2>&1)
    rc=$?
    if [ "$rc" -ne 2 ]; then
      echo "$script $args did not refuse before any change (rc=$rc): $out"
      status=1
    fi
  done
done

valid=$(make deploy STAGE=dev CDK="echo cdk-ran" 2>&1)
if ! grep -q 'cdk-ran deploy' <<<"$valid"; then
  echo "make deploy STAGE=dev does not run cdk deploy"
  status=1
fi

no_email=$(make admin STAGE=dev 2>&1)
if ! grep -q 'EMAIL is required' <<<"$no_email"; then
  echo "make admin without EMAIL did not stop: $no_email"
  status=1
fi

no_user=$(env -u CEAP_SMOKE_EMAIL -u CEAP_SMOKE_PASSWORD make smoke STAGE=dev 2>&1)
if ! grep -q 'CEAP_SMOKE_EMAIL and CEAP_SMOKE_PASSWORD are required' <<<"$no_user"; then
  echo "make smoke without the smoke user did not stop: $no_user"
  status=1
fi

no_login=$(env -u CEAP_SMOKE_EMAIL -u CEAP_SMOKE_PASSWORD make e2e-dev STAGE=dev 2>&1)
if [ $? -ne 0 ] || ! grep -q 'e2e-dev skipped' <<<"$no_login"; then
  echo "make e2e-dev without the smoke user did not skip: $no_login"
  status=1
fi
expect_stage_rejected e2e-dev "Dev"

driver=$(node loadtest/timeline/drive.mjs --self-test 2>&1)
if [ $? -ne 0 ] || ! grep -q 'route guard ok' <<<"$driver"; then
  echo "the timeline driver's route guard or watch loop is wrong: $driver"
  status=1
fi

planted=$(mktemp -d)
printf '# Planted\n\nSee [the guide](no-such-guide.md) and [the readme](%s).\n\n```text\n[in code](not-a-link.md)\n```\n' "$PWD/README.md" > "$planted/planted.md"
docs=$(./scripts/check-docs.sh "$planted/planted.md" 2>&1)
if [ $? -eq 0 ] || ! grep -q 'no-such-guide.md' <<<"$docs" || grep -q 'not-a-link.md' <<<"$docs"; then
  echo "the doc link check did not fail on exactly the planted broken link: $docs"
  status=1
fi
rm -rf "$planted"

frozen=$(./scripts/check-glue-frozen.sh 2>&1)
if [ $? -ne 0 ]; then
  echo "a frozen Glue path file changed since the milestone 51 base: $frozen"
  status=1
fi

[ "$status" -eq 0 ] && echo "make self-test: stage checks pass"
exit "$status"
