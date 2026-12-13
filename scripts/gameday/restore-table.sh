#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
SOURCE=ceap-$STAGE-state
TARGET=ceap-$STAGE-state-gameday

if [ "$ACTION" = undo ]; then
  aws dynamodb delete-table --table-name "$TARGET" >/dev/null 2>&1 || true
  aws dynamodb wait table-not-exists --table-name "$TARGET"
  note "deleted $TARGET"
  exit 0
fi
started=$(date +%s)
aws dynamodb restore-table-to-point-in-time --source-table-name "$SOURCE" --target-table-name "$TARGET" \
  --use-latest-restorable-time --billing-mode-override PAY_PER_REQUEST >/dev/null
note "restoring $SOURCE into $TARGET"
until [ "$(aws dynamodb describe-table --table-name "$TARGET" --query Table.TableStatus --output text 2>/dev/null)" = ACTIVE ]; do sleep 15; done
note "restored in $(($(date +%s) - started)) s"
for table in "$SOURCE" "$TARGET"; do
  note "$table items: $(aws dynamodb scan --table-name "$table" --select COUNT --query Count --output text | awk '{n += $1} END {print n}')"
done
