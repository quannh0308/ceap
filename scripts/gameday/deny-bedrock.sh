#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
KEY=CEAP_BEDROCK_MODEL_ID
DENIED=amazon.gameday-denied-v1:0
SAVED=${TMPDIR:-/tmp}/ceap-gameday-bedrock-$STAGE

for fn in "ceap-$STAGE-proposer" "ceap-$STAGE-api" "ceap-$STAGE-executor"; do
  current=$(read_env "$fn" "$KEY")
  if [ "$current" = None ]; then
    note "$fn calls no Bedrock model"
    continue
  fi
  if [ "$ACTION" = start ]; then
    [ "$current" = "$DENIED" ] || echo "$current" >"$SAVED-$fn"
    set_env "$fn" "$KEY" "$DENIED"
    note "$fn now calls $DENIED, which Bedrock refuses"
  else
    set_env "$fn" "$KEY" "$(cat "$SAVED-$fn")"
    rm -f "$SAVED-$fn"
    note "$fn calls $(read_env "$fn" "$KEY") again"
  fi
done
