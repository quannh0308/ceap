import json
from collections.abc import Mapping, Sequence
from typing import Any

import numpy as np
from numpy.typing import NDArray

from ceap_jobs.monitor.kinds import CATEGORICAL, CONTINUOUS, COUNT
from ceap_jobs.trust.stats import score_auc_fast

SEED = 7
DRAWS = 2000
CONFIRM = 10
SHOW = 5
LOWER = 0.005
MIN_LOW = 0.0005
MIN_EXAMPLES = 200
MIN_POSITIVES = 20
QUANTILE_BINS = 5
TOP_VALUES = 20
MAX_COUNT = 5
EPSILON = 1e-6
OTHER = "other"
MISSING = "missing"
NEW_LABELS = "new labels"
TEST_SET = "test set"
Floats = NDArray[np.float64]


def log_loss(chances: Floats, labels: Floats) -> Floats:
    p = np.clip(chances, EPSILON, 1 - EPSILON)
    out: Floats = -(labels * np.log(p) + (1 - labels) * np.log(1 - p))
    return out


def constant_loss(rate: Floats | float) -> Floats:
    b = np.clip(np.asarray(rate, float), EPSILON, 1 - EPSILON)
    out: Floats = -(b * np.log(b) + (1 - b) * np.log(1 - b))
    return out


def measure_excess(loss: Floats, labels: Floats) -> float:
    return float(loss.mean() - constant_loss(labels.mean()))


def number(value: Any) -> float:
    return float("nan") if value is None else float(value)


def cut_continuous(values: Sequence[Any]) -> tuple[list[str], NDArray[np.int64]]:
    x = np.asarray([number(v) for v in values], float)
    known = x[~np.isnan(x)]
    if not len(known):
        return [MISSING], np.zeros(len(x), np.int64)
    edges = sorted(set(np.quantile(known, np.linspace(0, 1, QUANTILE_BINS + 1)[1:-1]).round(4)))
    labels = [f"under {edges[0]:g}"]
    labels += [f"{a:g} to under {b:g}" for a, b in zip(edges, edges[1:], strict=False)]
    labels.append(f"{edges[-1]:g} or more")
    idx = np.searchsorted(np.asarray(edges), np.nan_to_num(x, nan=0.0), side="right")
    idx[np.isnan(x)] = len(labels)
    return [*labels, MISSING], idx.astype(np.int64)


def cut_count(values: Sequence[Any]) -> tuple[list[str], NDArray[np.int64]]:
    x = np.asarray([number(v) for v in values], float)
    labels = [*(str(i) for i in range(MAX_COUNT + 1)), f"{MAX_COUNT + 1} or more", MISSING]
    idx = np.clip(np.nan_to_num(x, nan=-1.0), -1, MAX_COUNT + 1).astype(np.int64)
    idx[idx < 0] = len(labels) - 1
    return labels, idx


def cut_categorical(values: Sequence[Any]) -> tuple[list[str], NDArray[np.int64]]:
    raw = [None if v is None else str(v) for v in values]
    counts: dict[str, int] = {}
    for v in raw:
        if v is not None:
            counts[v] = counts.get(v, 0) + 1
    top = sorted(counts, key=lambda v: (-counts[v], v))[:TOP_VALUES]
    where = {v: i for i, v in enumerate(top)}
    idx = np.asarray([where.get(v, len(top)) if v is not None else len(top) for v in raw])
    return [*top, OTHER], idx.astype(np.int64)


CUTS = {CONTINUOUS: cut_continuous, COUNT: cut_count, CATEGORICAL: cut_categorical}


def build_slices(
    rows: Sequence[Mapping[str, Any]], kinds: Mapping[str, str]
) -> list[dict[str, Any]]:
    out = []
    for feature, kind in kinds.items():
        labels, idx = CUTS[kind]([r.get(feature) for r in rows])
        for i, label in enumerate(labels):
            members = np.flatnonzero(idx == i)
            out.append({"feature": feature, "value": label, "rows": members})
    return out


def bootstrap_excess(loss: Floats, labels: Floats, rng: np.random.Generator, draws: int) -> Floats:
    pick = rng.integers(0, len(loss), (draws, len(loss)))
    out: Floats = loss[pick].mean(axis=1) - constant_loss(labels[pick].mean(axis=1))
    return out


def describe_slice(
    s: Mapping[str, Any], chances: Floats, labels: Floats, loss: Floats
) -> dict[str, Any]:
    rows = s["rows"]
    y, p = labels[rows], chances[rows]
    positives = int(y.sum())
    auc = score_auc_fast(p, y.astype(np.int64)) if 0 < positives < len(rows) else None
    return {
        "feature": s["feature"],
        "value": s["value"],
        "examples": len(rows),
        "positives": positives,
        "auc": None if auc is None else round(auc, 4),
        "calibrationGap": round(float(p.mean() - y.mean()), 4),
        "excess": round(measure_excess(loss[rows], y), 4),
        "errorShare": round(float(loss[rows].sum() / loss.sum()), 4),
        "rowShare": round(len(rows) / len(labels), 4),
    }


def is_small(s: Mapping[str, Any], labels: Floats) -> bool:
    rows = s["rows"]
    return len(rows) < MIN_EXAMPLES or labels[rows].sum() < MIN_POSITIVES


def confirm_slices(
    slices: Sequence[dict[str, Any]],
    chances: Floats,
    labels: Floats,
    draws: int,
) -> tuple[list[dict[str, Any]], int, int]:
    rng = np.random.default_rng(SEED)
    half_a = rng.permutation(len(labels)) < len(labels) // 2
    loss = log_loss(chances, labels)
    eligible = [s for s in slices if not is_small(s, labels)]
    ranked = []
    for s in eligible:
        a = s["rows"][half_a[s["rows"]]]
        if len(a) and labels[a].sum() > 0:
            ranked.append((measure_excess(loss[a], labels[a]), s))
    ranked.sort(key=lambda t: (-t[0], t[1]["feature"], t[1]["value"]))
    shown = []
    for excess_a, s in ranked[:CONFIRM]:
        b = s["rows"][~half_a[s["rows"]]]
        if not len(b):
            continue
        spread = bootstrap_excess(loss[b], labels[b], rng, draws)
        low, high = float(np.quantile(spread, LOWER)), float(np.quantile(spread, 1 - LOWER))
        if low >= MIN_LOW:
            row = describe_slice(s, chances, labels, loss)
            row |= {"excessA": round(excess_a, 4), "low": round(low, 4), "high": round(high, 4)}
            row["excessB"] = round(measure_excess(loss[b], labels[b]), 4)
            shown.append(row)
    shown.sort(key=lambda r: (-r["excessB"], r["feature"], r["value"]))
    return shown[:SHOW], len(slices) - len(eligible), len(shown)


def rank_drift_impact(
    features: Sequence[Mapping[str, Any]], weights: Mapping[str, float]
) -> list[dict[str, Any]]:
    over = [f for f in features if f["psi"] > f["nullPsi"] and f.get("feature") != "chance"]
    raw = [(f, weights.get(str(f["feature"]), 0.0) * float(f["psi"])) for f in over]
    total = sum(v for _, v in raw)
    if total <= 0:
        return []
    ranked = sorted(raw, key=lambda t: (-t[1], str(t[0]["feature"])))[:SHOW]
    return [
        {
            "feature": f["feature"],
            "psi": f["psi"],
            "nullPsi": f["nullPsi"],
            "importance": round(weights.get(str(f["feature"]), 0.0), 4),
            "impact": round(v / total, 4),
        }
        for f, v in ranked
    ]


def analyse(
    rows: Sequence[Mapping[str, Any]],
    chances: Sequence[float],
    kinds: Mapping[str, str],
    draws: int = DRAWS,
) -> dict[str, Any]:
    labels = np.asarray([float(r["label"]) for r in rows], float)
    p = np.asarray(chances, float)
    slices = build_slices(rows, kinds)
    shown, small, held = confirm_slices(slices, p, labels, draws)
    return {
        "examples": len(rows),
        "positives": int(labels.sum()),
        "slices": len(slices),
        "tooSmall": small,
        "confirmed": shown,
        "held": held,
        "draws": draws,
        "level": 1 - LOWER,
    }


def gaps_item(ref: str, data_version: int, body: Mapping[str, Any]) -> dict[str, Any]:
    return {
        "pk": {"S": f"GAPS#{ref}"},
        "sk": {"S": f"T#{data_version:06d}"},
        "body": {"S": json.dumps(body, sort_keys=True, default=str)},
    }
