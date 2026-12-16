import json
import math
from collections.abc import Iterable, Mapping, Sequence
from datetime import date
from typing import Any, Protocol

AGREE_WITHIN = 0.01
AGREE_SHARE = 0.99
PSI_LIMIT = 0.2
BATCH_WRITE = 25
WRITE_TRIES = 5


class ItemWriter(Protocol):
    def batch_write_item(self, **kwargs: Any) -> Any: ...
    def put_item(self, **kwargs: Any) -> Any: ...
    def query(self, **kwargs: Any) -> Any: ...


def build_vector(row: Mapping[str, Any], columns: Sequence[str]) -> dict[str, float]:
    return {c: float(row.get(c) or 0.0) for c in columns}


def feature_item(program: str, subject: str, vector: Mapping[str, float]) -> dict[str, Any]:
    return {
        "pk": {"S": f"FEATURES#{program}"},
        "sk": {"S": f"SUBJECT#{subject}"},
        "features": {"M": {k: {"N": repr(v)} for k, v in vector.items()}},
    }


def write_feature_rows(
    db: ItemWriter,
    table: str,
    program: str,
    rows: Sequence[Mapping[str, Any]],
    columns: Sequence[str],
) -> int:
    items = [feature_item(program, r["subject"], build_vector(r, columns)) for r in rows]
    for start in range(0, len(items), BATCH_WRITE):
        send_chunk(db, table, items[start : start + BATCH_WRITE])
    return len(items)


def send_chunk(db: ItemWriter, table: str, items: Sequence[Mapping[str, Any]]) -> None:
    unsent: Any = {table: [{"PutRequest": {"Item": i}} for i in items]}
    for _ in range(WRITE_TRIES):
        unsent = db.batch_write_item(RequestItems=unsent).get("UnprocessedItems") or {}
        if not unsent:
            return


def read_online_scores(db: ItemWriter, table: str, program: str, day: date) -> dict[str, float]:
    scores: dict[str, float] = {}
    args: dict[str, Any] = {
        "TableName": table,
        "KeyConditionExpression": "pk = :pk",
        "ExpressionAttributeValues": {":pk": {"S": f"ONLINE#{program}#{day.isoformat()}"}},
    }
    while True:
        out = db.query(**args)
        for item in out.get("Items", []):
            scores[item["subject"]["S"]] = float(item["score"]["N"])
        if "LastEvaluatedKey" not in out:
            return scores
        args["ExclusiveStartKey"] = out["LastEvaluatedKey"]


def measure_agreement(
    online: Mapping[str, float], batch: Iterable[tuple[str, float]]
) -> dict[str, Any]:
    pairs = [(online[s], b) for s, b in batch if s in online]
    agreed = sum(1 for o, b in pairs if abs(o - b) <= AGREE_WITHIN)
    share = agreed / len(pairs) if pairs else 0.0
    leave = bool(pairs) and share >= AGREE_SHARE
    return {"pairs": len(pairs), "agreed": agreed, "share": share, "leaveShadow": leave}


def write_agreement(
    db: ItemWriter, table: str, program: str, day: date, a: Mapping[str, Any]
) -> None:
    db.put_item(
        TableName=table,
        Item={
            "pk": {"S": f"AGREEMENT#{program}"},
            "sk": {"S": f"DAY#{day.isoformat()}"},
            "pairs": {"N": str(a["pairs"])},
            "agreed": {"N": str(a["agreed"])},
            "share": {"N": repr(a["share"])},
            "leaveShadow": {"BOOL": a["leaveShadow"]},
        },
    )


def measure_psi(expected: Sequence[float], actual: Sequence[float], bins: int = 10) -> float:
    if not expected or not actual:
        return 0.0
    edges = sorted(expected)
    cuts = [edges[min(len(edges) - 1, (i * len(edges)) // bins)] for i in range(1, bins)]
    e, a = bucket_shares(expected, cuts), bucket_shares(actual, cuts)
    return sum((x - y) * math.log(x / y) for x, y in zip(a, e, strict=True))


def bucket_shares(values: Sequence[float], cuts: Sequence[float]) -> list[float]:
    counts = [0] * (len(cuts) + 1)
    for v in values:
        counts[sum(1 for c in cuts if v > c)] += 1
    return [max(c / len(values), 1e-4) for c in counts]


def find_drift(
    train: Mapping[str, Sequence[float]], recent: Mapping[str, Sequence[float]]
) -> dict[str, float]:
    return {f: measure_psi(train[f], recent.get(f, [])) for f in sorted(train)}


def write_drift(
    db: ItemWriter, table: str, program: str, day: date, psi: Mapping[str, float]
) -> list[str]:
    drifted = [f for f, v in psi.items() if v > PSI_LIMIT]
    db.put_item(
        TableName=table,
        Item={
            "pk": {"S": f"DRIFT#{program}"},
            "sk": {"S": f"WEEK#{day.isoformat()}"},
            "psi": {"M": {f: {"N": repr(v)} for f, v in psi.items()}},
            "drifted": {"L": [{"S": f} for f in drifted]},
        },
    )
    return drifted


def build_drift_event(bus: str, program: str, day: date, drifted: Sequence[str]) -> dict[str, Any]:
    detail = {
        "itemId": f"drift-{program}-{day.isoformat()}",
        "subject": program,
        "detail": f"Inputs of {program} drifted (PSI over {PSI_LIMIT}): {', '.join(drifted)}",
    }
    return {
        "Source": "ceap",
        "DetailType": "ModelDrifted",
        "EventBusName": bus,
        "Detail": json.dumps(detail),
    }


def write_health(
    db: ItemWriter, table: str, model: str, day: date, psi: Mapping[str, float]
) -> dict[str, Any]:
    rows = [
        {"feature": f, "kind": "continuous", "psi": round(v, 4), "state": judge_psi(v)}
        for f, v in sorted(psi.items(), key=lambda kv: -kv[1])
    ]
    drifted = [str(r["feature"]) for r in rows if r["state"] == "drifted"]
    state = (
        "attention"
        if drifted
        else ("watch" if any(r["state"] == "watch" for r in rows) else "healthy")
    )
    reason = f"PSI over {PSI_LIMIT}: {', '.join(drifted)}" if drifted else "no input PSI over 0.1"
    body = {
        "ref": model,
        "path": "program",
        "day": day.isoformat(),
        "state": state,
        "reason": reason,
        "drift": {"records": None, "tooFew": False, "features": rows, "prediction": None},
        "check": "weekly PSI of the inputs against the training features",
    }
    db.put_item(
        TableName=table,
        Item={
            "pk": {"S": f"HEALTH#{model}"},
            "sk": {"S": f"T#{day:%Y%m%d}"},
            "body": {"S": json.dumps(body, sort_keys=True)},
            "state": {"S": state},
        },
    )
    return body


def judge_psi(v: float) -> str:
    if v > PSI_LIMIT:
        return "drifted"
    return "watch" if v > 0.1 else "stable"
