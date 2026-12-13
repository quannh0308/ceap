#!/usr/bin/env bash
set -euo pipefail

STAGE=${1:-}
ACTION=${2:-}
if [ "$STAGE" != dev ]; then
  echo "game days change the dev stage only, not '$STAGE'" >&2
  exit 2
fi
case "$ACTION" in start | undo) ;; *)
  echo "usage: $0 dev start|undo" >&2
  exit 2
  ;;
esac
export AWS_PAGER=""

note() { printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*"; }

set_env() {
  local fn=$1 key=$2 value=$3 vars
  vars=$(aws lambda get-function-configuration --function-name "$fn" --query Environment.Variables --output json |
    KEY=$key VALUE=$value python3 -c 'import json, os, sys; v = json.load(sys.stdin); v[os.environ["KEY"]] = os.environ["VALUE"]; print(json.dumps({"Variables": v}))')
  aws lambda update-function-configuration --function-name "$fn" --environment "$vars" >/dev/null
  aws lambda wait function-updated --function-name "$fn"
}

read_env() {
  aws lambda get-function-configuration --function-name "$1" --query "Environment.Variables.$2" --output text
}
