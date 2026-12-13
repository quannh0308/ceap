#!/usr/bin/env bash
set -euo pipefail
stage=${1:?usage: loadtest/run-api.sh <stage> [rate] [duration]}
[ "$stage" = dev ] || { echo "the API load test runs on the dev stage only" >&2; exit 2; }
: "${CEAP_SMOKE_EMAIL:?set CEAP_SMOKE_EMAIL}" "${CEAP_SMOKE_PASSWORD:?set CEAP_SMOKE_PASSWORD}"
output() { aws cloudformation describe-stacks --stack-name "$1" --query "Stacks[0].Outputs[?OutputKey=='$2'].OutputValue" --output text; }
api=$(output "ceap-$stage-control" ApiUrl)
client=$(output "ceap-$stage-foundation" UserPoolClientId)
CEAP_TOKEN=$(aws cognito-idp initiate-auth --client-id "$client" --auth-flow USER_PASSWORD_AUTH \
  --auth-parameters "USERNAME=$CEAP_SMOKE_EMAIL,PASSWORD=$CEAP_SMOKE_PASSWORD" --query AuthenticationResult.IdToken --output text)
export CEAP_TOKEN CEAP_API_URL=$api RATE=${2:-50} DURATION=${3:-10m}
cd "$(dirname "$0")"
mise exec k6@1 -- k6 run --quiet --summary-export "${CEAP_LOAD_SUMMARY:-summary.json}" api.js
