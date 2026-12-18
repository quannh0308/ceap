from typing import Any

from pyspark.sql import DataFrame

from ceap_jobs.brain.generic import Spec
from ceap_jobs.brain.outcome import Items, shares_of
from ceap_jobs.monitor import health, stats
from ceap_jobs.monitor.drift import DRIFTED, PSI_DRIFTED, PSI_WATCH, STABLE, WATCH


def judge_psi(psi: float) -> str:
    if psi >= PSI_DRIFTED:
        return DRIFTED
    return WATCH if psi >= PSI_WATCH else STABLE


def compare(name: str, ref: list[float], now: list[float]) -> dict[str, Any]:
    psi = stats.measure_psi(ref, now)
    return {
        "feature": name,
        "kind": "continuous",
        "psi": round(psi, 4),
        "state": judge_psi(psi),
        "refShares": ref,
        "nowShares": now,
    }


def measure_drift(
    db: Items,
    table: str,
    spec: Spec,
    champion: dict[str, Any],
    scored: DataFrame,
    version: int,
    stamp: str,
) -> dict[str, Any]:
    """PSI of the chance and the top 20 recipe features against the champion's test window, counted
    in Spark.
    """
    reference, ref_shares = champion.get("reference") or {}, champion.get("referenceShares") or {}
    now = shares_of(scored, reference)
    rows = [compare(c, ref_shares[c], now[c]) for c in reference if c in ref_shares]
    prediction = next((r for r in rows if r["feature"] == "chance"), None)
    features = sorted((r for r in rows if r["feature"] != "chance"), key=lambda r: -r["psi"])
    found = {
        "records": int(scored.count()),
        "tooFew": False,
        "features": features,
        "prediction": prediction,
    }
    name = f"{spec['name']}@{spec['dataset']}"
    flags = health.find_flags(found, {})
    previous = health.read_previous(db, table, name, version) or {}
    state, reason = health.judge_health(found, flags, previous.get("flags", []), False, False)
    body = {
        "ref": name,
        "dataVersion": version,
        "at": stamp,
        "state": state,
        "reason": reason,
        "flags": flags,
        "modelVersion": champion.get("run"),
        "referenceDataVersion": champion.get("dataVersion"),
        "drift": found,
        "concept": {
            "state": "not_measured",
            "reason": "outcome models are judged on the newest test window at relearn",
        },
    }
    db.put_item(TableName=table, Item=health.health_item(name, version, body))
    return {
        "state": state,
        "reason": reason,
        "flags": flags,
        "chancePsi": prediction["psi"] if prediction else None,
    }
