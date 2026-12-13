#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
FN=ceap-$STAGE-api
KEY=CEAP_TEST_WEBHOOK_STATUS

if [ "$ACTION" = start ]; then
  set_env "$FN" "$KEY" 500
  note "the stage test webhook, the outside app of the route and hold smokes, now answers 500"
else
  set_env "$FN" "$KEY" 0
  note "the stage test webhook answers normally again"
fi
