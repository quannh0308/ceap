#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
WORKGROUP=ceap-$STAGE
QUERIES=${QUERIES:-30}
CATALOG="s3tablescatalog/ceap-$STAGE-tables"

if [ "$ACTION" = undo ]; then
  for id in $(aws athena list-query-executions --work-group "$WORKGROUP" --max-results 50 --query QueryExecutionIds --output text); do
    state=$(aws athena get-query-execution --query-execution-id "$id" --query QueryExecution.Status.State --output text)
    sql=$(aws athena get-query-execution --query-execution-id "$id" --query QueryExecution.Query --output text)
    case "$state:$sql" in QUEUED:*gameday* | RUNNING:*gameday*) aws athena stop-query-execution --query-execution-id "$id" && note "stopped $id" ;; esac
  done
  exit 0
fi
TABLE=${TABLE:?set TABLE to a large ceap table, for example ds_load_<stamp>}
for n in $(seq "$QUERIES"); do
  aws athena start-query-execution --work-group "$WORKGROUP" --query-execution-context "Catalog=$CATALOG,Database=ceap" \
    --query-string "SELECT /* gameday $n */ count(DISTINCT concat(stock_code, description, invoice)) FROM \"$TABLE\"" >/dev/null
done
note "started $QUERIES heavy queries in $WORKGROUP"
