import json
from collections.abc import Mapping, Sequence
from typing import Any, Protocol

from ceap_jobs.monitor.drift import DRIFTED, WATCH

HEALTHY = "healthy"
ATTENTION = "attention"
NOT_MONITORED = "not_monitored"
STATE_SK = "STATE"


class Items(Protocol):
    def put_item(self, **kwargs: Any) -> Any: ...

    def get_item(self, **kwargs: Any) -> Any: ...

    def query(self, **kwargs: Any) -> Any: ...


def find_flags(drift: Mapping[str, Any], concept: Mapping[str, Any]) -> list[str]:
    flags = [f"drift:{r['feature']}" for r in drift.get("features", []) if r["state"] == DRIFTED]
    prediction = drift.get("prediction")
    if prediction and prediction["state"] == DRIFTED:
        flags.append("drift:chance")
    if concept.get("state") == "drifted":
        flags.append("concept")
    return flags


def has_watch(drift: Mapping[str, Any]) -> bool:
    rows = [*drift.get("features", []), *([drift["prediction"]] if drift.get("prediction") else [])]
    return any(r["state"] == WATCH for r in rows)


def judge_health(
    drift: Mapping[str, Any],
    flags: Sequence[str],
    previous: Sequence[str],
    failed: bool,
    labels_late: bool,
) -> tuple[str, str]:
    held = sorted(set(flags) & set(previous))
    if failed:
        return ATTENTION, "the model version failed its label checks"
    if drift.get("tooFew"):
        return NOT_MONITORED, f"too few records to judge ({drift['records']}, need 500)"
    if held:
        return ATTENTION, "the same flag on 2 data versions in a row: " + ", ".join(held)
    if flags:
        return WATCH, "flagged on this data version only: " + ", ".join(flags)
    if has_watch(drift):
        return WATCH, "a feature is in watch"
    if labels_late:
        return WATCH, "no new labels within the label horizon"
    return HEALTHY, "no feature moved beyond noise"


def health_item(ref: str, data_version: int, body: Mapping[str, Any]) -> dict[str, Any]:
    return {
        "pk": {"S": f"HEALTH#{ref}"},
        "sk": {"S": f"T#{data_version:06d}"},
        "body": {"S": json.dumps(body, sort_keys=True, default=str)},
        "state": {"S": str(body["state"])},
    }


def read_previous(db: Items, table: str, ref: str, data_version: int) -> dict[str, Any] | None:
    out = db.query(
        TableName=table,
        KeyConditionExpression="pk = :pk",
        ExpressionAttributeValues={":pk": {"S": f"HEALTH#{ref}"}},
        ScanIndexForward=False,
    )
    older = [
        i
        for i in out.get("Items", [])
        if i["sk"]["S"].startswith("T#") and int(i["sk"]["S"][2:]) < data_version
    ]
    older.sort(key=lambda i: i["sk"]["S"], reverse=True)
    return json.loads(older[0]["body"]["S"]) if older else None


def settle_state(
    db: Items, table: str, ref: str, state: str, reason: str, version: int = 0
) -> str | None:
    key = {"pk": {"S": f"HEALTHSTATE#{ref}"}, "sk": {"S": STATE_SK}}
    got = db.get_item(TableName=table, Key=key).get("Item")
    old = got["state"]["S"] if got else None
    if old == state or (got and int(got.get("version", {}).get("N", "0")) > version):
        return None
    item = key | {"state": {"S": state}, "reason": {"S": reason}, "version": {"N": str(version)}}
    db.put_item(TableName=table, Item=item)
    if state == NOT_MONITORED or (old is None and state == HEALTHY):
        return None
    return old or NOT_MONITORED


def drift_event(
    bus: str, ref: str, old: str, state: str, reason: str, version: int
) -> dict[str, Any]:
    detail = {
        "itemId": f"health-{ref}-{version}",
        "subject": ref,
        "detail": f"Model health of {ref} changed from {old} to {state}: {reason}",
    }
    return {
        "Source": "ceap",
        "DetailType": "ModelDrifted",
        "EventBusName": bus,
        "Detail": json.dumps(detail),
    }
