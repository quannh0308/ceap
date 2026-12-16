import json
import random
from collections.abc import Mapping, Sequence
from datetime import UTC, datetime, timedelta
from typing import Any, Protocol

import numpy as np

from ceap_jobs.monitor.concept import bound
from ceap_jobs.trust.stats import score_auc_fast

WINDOW_DAYS = 180
LONG_WINDOW_DAYS = 365
LONG_HORIZON = ("repurchase",)
REPLAY_SHARE = 0.3
TEST_SHARE = 0.2
SEED = 7
DRAWS = 1000
OFF, PROPOSE, AUTO = "off", "propose", "auto"
RUNG = 3
PROPOSED = "proposed"
GATE_FAILED = "failed_gate"


class Items(Protocol):
    def put_item(self, **kwargs: Any) -> Any: ...

    def get_item(self, **kwargs: Any) -> Any: ...


def read_mode(outcome: Mapping[str, Any]) -> tuple[str, bool]:
    remedy = outcome.get("remedy") or {}
    mode = str(remedy.get("mode") or PROPOSE)
    return mode, bool(remedy.get("retrain", True))


def window_days(outcome: str) -> int:
    return LONG_WINDOW_DAYS if outcome in LONG_HORIZON else WINDOW_DAYS


def build_window(
    rows: Sequence[dict[str, Any]], outcome: str
) -> tuple[list[dict[str, Any]], dict[str, Any]]:
    ordered = sorted(rows, key=lambda r: (r["label_time"], str(r["entity_key"])))
    if not ordered:
        return [], {"windowDays": window_days(outcome)}
    start = ordered[-1]["label_time"] - timedelta(days=window_days(outcome))
    window = [r for r in ordered if r["label_time"] >= start]
    older = [r for r in ordered if r["label_time"] < start]
    cut = len(window) - max(1, int(len(window) * TEST_SHARE))
    train, test = window[:cut], window[cut:]
    replay = random.Random(SEED).sample(older, int(len(older) * REPLAY_SHARE))
    replay.sort(key=lambda r: (r["label_time"], str(r["entity_key"])))
    out = [r | {"split": "train"} for r in (*replay, *train)]
    out += [r | {"split": "test"} for r in test]
    info = {
        "windowDays": window_days(outcome),
        "windowFrom": start.strftime("%Y-%m-%dT%H:%M:%SZ"),
        "testFrom": test[0]["label_time"].strftime("%Y-%m-%dT%H:%M:%SZ"),
        "replayShare": REPLAY_SHARE,
        "replay": len(replay),
        "train": len(train),
        "test": len(test),
    }
    return out, info


def judge_retrain(
    labels: Sequence[int],
    new: Sequence[float],
    current: Sequence[float],
    draws: int = DRAWS,
) -> dict[str, Any]:
    y = np.asarray(labels, np.int64)
    a, b = np.asarray(new, float), np.asarray(current, float)
    rng = np.random.default_rng(SEED)
    gaps = []
    for _ in range(draws):
        i = rng.integers(0, len(y), len(y))
        gaps.append(score_auc_fast(a[i], y[i]) - score_auc_fast(b[i], y[i]))
    spread = bound(gaps)
    return {
        "auc": round(score_auc_fast(a, y), 4),
        "currentAuc": round(score_auc_fast(b, y), 4),
        "gapLow": spread["low"],
        "gapHigh": spread["high"],
        "passed": spread["low"] > 0,
    }


def remedy_item(ref: str, sk: str, body: Mapping[str, Any]) -> dict[str, Any]:
    return {
        "pk": {"S": f"REMEDY#{ref}"},
        "sk": {"S": sk},
        "body": {"S": json.dumps(body, sort_keys=True, default=str)},
    }


def record_event(
    db: Items, table: str, ref: str, action: str, text: str, extra: Mapping[str, Any]
) -> None:
    at = datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%S.%fZ")
    body = {"at": at[:19] + "Z", "rung": RUNG, "action": action, "text": text} | dict(extra)
    db.put_item(TableName=table, Item=remedy_item(ref, f"E#{at}", body))


def record_proposal(db: Items, table: str, ref: str, body: Mapping[str, Any]) -> None:
    db.put_item(TableName=table, Item=remedy_item(ref, f"PROPOSAL#{RUNG}", body))
