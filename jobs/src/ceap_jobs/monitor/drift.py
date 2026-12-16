import random
from collections.abc import Mapping, Sequence
from typing import Any

import numpy as np

from ceap_jobs.monitor import stats
from ceap_jobs.monitor.kinds import CONTINUOUS, KINDS

STABLE = "stable"
WATCH = "watch"
DRIFTED = "drifted"
PSI_WATCH = 0.1
PSI_DRIFTED = 0.2
KS_WATCH = 0.1
KS_DRIFTED = 0.2
MISSING_MOVE = 0.10
MIN_RECORDS = 500
SAMPLE_SIZE = 20000
NULL_DRAWS = 500
SEED = 7
CHANCE = "chance"
Row = Mapping[str, Any]


def column(rows: Sequence[Row], name: str) -> list[Any]:
    return [r.get(name) for r in rows]


def describe(spec: stats.Spec, values: Sequence[Any]) -> dict[str, Any]:
    idx = stats.assign_bins(spec, values)
    shares = stats.share_bins(idx, stats.count_bins(spec))
    return spec | {
        "shares": [round(s, 6) for s in shares],
        "missing": round(stats.missing_share(idx), 6),
    }


def build_reference(
    scoring: Sequence[Row],
    train: Sequence[Row],
    chances: Sequence[float],
    kinds: Mapping[str, str] = KINDS,
) -> tuple[dict[str, Any], list[dict[str, Any]]]:
    features = {
        f: describe(stats.build_spec(k, column(scoring, f)), column(scoring, f))
        for f, k in kinds.items()
    }
    chance_spec = stats.build_spec(CONTINUOUS, list(chances))
    skew = {f: measure_skew(features[f], column(train, f)) for f in kinds}
    ref = {
        "records": len(scoring),
        "trainRecords": len(train),
        "features": features,
        "chances": describe(chance_spec, list(chances)),
        "skew": skew,
    }
    rows = [dict(r) | {CHANCE: float(p)} for r, p in zip(scoring, chances, strict=True)]
    pick = random.Random(SEED).sample(range(len(rows)), min(SAMPLE_SIZE, len(rows)))
    return ref, [{k: rows[i].get(k) for k in (*kinds, CHANCE)} for i in sorted(pick)]


def measure_skew(ref: Mapping[str, Any], train: Sequence[Any]) -> dict[str, Any]:
    now = describe(spec_of(ref), train)
    psi = stats.measure_psi(ref["shares"], now["shares"])
    move = abs(now["missing"] - ref["missing"])
    return {
        "psi": round(psi, 4),
        "missingTrain": now["missing"],
        "missingScoring": ref["missing"],
        "skewed": psi > PSI_DRIFTED or move > MISSING_MOVE,
    }


def spec_of(described: Mapping[str, Any]) -> stats.Spec:
    return {k: v for k, v in described.items() if k in ("kind", "edges", "values")}


def judge_feature(psi: float, ks: float | None, null: Mapping[str, float], move: float) -> str:
    over_psi = psi > null["psi"]
    k = ks if ks is not None else 0.0
    over_ks = ks is not None and k > null["ks"]
    if move > MISSING_MOVE or (over_psi and psi > PSI_DRIFTED) or (over_ks and k > KS_DRIFTED):
        return DRIFTED
    if (over_psi and psi > PSI_WATCH) or (over_ks and k > KS_WATCH):
        return WATCH
    return STABLE


def compare_one(
    name: str,
    ref: Mapping[str, Any],
    sample: Sequence[Any],
    values: Sequence[Any],
    rng: np.random.Generator,
    draws: int,
) -> dict[str, Any]:
    spec = spec_of(ref)
    now = describe(spec, values)
    psi = stats.measure_psi(ref["shares"], now["shares"])
    continuous = spec["kind"] == CONTINUOUS
    ks = (
        stats.measure_ks(stats.to_numbers(sample), stats.to_numbers(values)) if continuous else None
    )
    null = stats.draw_null(spec, ref["shares"], sample, len(values), draws, rng)
    move = abs(now["missing"] - ref["missing"])
    out = {
        "feature": name,
        "kind": spec["kind"],
        "psi": round(psi, 4),
        "nullPsi": round(null["psi"], 4),
        "missingRef": ref["missing"],
        "missingNow": now["missing"],
        "state": judge_feature(psi, ks, null, move),
        "bins": stats.label_bins(spec),
        "refShares": ref["shares"],
        "nowShares": now["shares"],
    }
    if ks is not None:
        out |= {"ks": round(ks, 4), "nullKs": round(null["ks"], 4)}
    return out


def compare(
    ref: Mapping[str, Any],
    sample: Sequence[Row],
    now: Sequence[Row],
    chances: Sequence[float],
    draws: int = NULL_DRAWS,
) -> dict[str, Any]:
    n = len(now)
    if n < MIN_RECORDS:
        return {"records": n, "tooFew": True, "features": [], "prediction": None}
    rng = np.random.default_rng(SEED)
    features = [
        compare_one(f, ref["features"][f], column(sample, f), column(now, f), rng, draws)
        for f in ref["features"]
    ]
    prediction = compare_one(
        CHANCE, ref["chances"], column(sample, CHANCE), list(chances), rng, draws
    )
    order = {DRIFTED: 0, WATCH: 1, STABLE: 2}
    features.sort(key=lambda r: (order[r["state"]], -r["psi"], r["feature"]))
    return {"records": n, "tooFew": False, "features": features, "prediction": prediction}
