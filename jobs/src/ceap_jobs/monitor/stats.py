from collections import Counter
from collections.abc import Sequence
from typing import Any

import numpy as np
from numpy.typing import NDArray

from ceap_jobs.monitor.kinds import CATEGORICAL, CONTINUOUS, COUNT

BINS = 10
TOP_VALUES = 20
COUNT_TOP = 6
FLOOR = 1e-4
OTHER = "other"
MISSING = -1
Spec = dict[str, Any]


def to_numbers(values: Sequence[Any]) -> NDArray[np.float64]:
    return np.asarray([np.nan if v is None else float(v) for v in values], float)


def find_edges(values: NDArray[np.float64], bins: int = BINS) -> list[float]:
    known = values[~np.isnan(values)]
    if not len(known):
        return []
    cuts = np.quantile(known, [i / bins for i in range(1, bins)])
    return sorted({round(float(c), 6) for c in cuts})


def build_spec(kind: str, values: Sequence[Any]) -> Spec:
    if kind == CATEGORICAL:
        counted = Counter(str(v) for v in values if v is not None)
        top = sorted(counted.items(), key=lambda kv: (-kv[1], kv[0]))[:TOP_VALUES]
        return {"kind": kind, "values": [k for k, _ in top]}
    if kind == COUNT:
        return {"kind": kind}
    return {"kind": CONTINUOUS, "edges": find_edges(to_numbers(values))}


def count_bins(spec: Spec) -> int:
    if spec["kind"] == CATEGORICAL:
        return len(spec["values"]) + 1
    if spec["kind"] == COUNT:
        return COUNT_TOP + 1
    return len(spec["edges"]) + 1


def label_bins(spec: Spec) -> list[str]:
    if spec["kind"] == CATEGORICAL:
        return [*spec["values"], OTHER]
    if spec["kind"] == COUNT:
        return [*(str(i) for i in range(COUNT_TOP)), f"{COUNT_TOP} or more"]
    edges = spec["edges"]
    if not edges:
        return ["all"]
    inner = [f"{a:g} to {b:g}" for a, b in zip(edges, edges[1:], strict=False)]
    return [f"up to {edges[0]:g}", *inner, f"over {edges[-1]:g}"]


def assign_bins(spec: Spec, values: Sequence[Any]) -> NDArray[np.int64]:
    if spec["kind"] == CATEGORICAL:
        index = {v: i for i, v in enumerate(spec["values"])}
        other = len(spec["values"])
        out = [MISSING if v is None else index.get(str(v), other) for v in values]
        return np.asarray(out, np.int64)
    numbers = to_numbers(values)
    if spec["kind"] == COUNT:
        idx = np.clip(np.floor(np.nan_to_num(numbers, nan=0.0)), 0, COUNT_TOP).astype(np.int64)
    else:
        idx = np.searchsorted(np.asarray(spec["edges"], float), numbers, side="right")
        idx = idx.astype(np.int64)
    idx[np.isnan(numbers)] = MISSING
    return idx


def share_bins(idx: NDArray[np.int64], bins: int) -> list[float]:
    known = idx[idx != MISSING]
    if not len(known):
        return [0.0] * bins
    counts = np.bincount(known, minlength=bins)[:bins]
    return [float(c) / len(known) for c in counts]


def missing_share(idx: NDArray[np.int64]) -> float:
    return float(np.mean(idx == MISSING)) if len(idx) else 0.0


def measure_psi(reference: Sequence[float], now: Sequence[float]) -> float:
    r = np.maximum(np.asarray(reference, float), FLOOR)
    n = np.maximum(np.asarray(now, float), FLOOR)
    return float(np.sum((n - r) * np.log(n / r)))


def measure_ks(reference: NDArray[np.float64], now: NDArray[np.float64]) -> float:
    a = np.sort(reference[~np.isnan(reference)])
    b = np.sort(now[~np.isnan(now)])
    if not len(a) or not len(b):
        return 0.0
    points = np.concatenate([a, b])
    fa = np.searchsorted(a, points, side="right") / len(a)
    fb = np.searchsorted(b, points, side="right") / len(b)
    return float(np.max(np.abs(fa - fb)))


def quantile_95(values: Sequence[float]) -> float:
    return float(np.quantile(np.asarray(values, float), 0.95)) if len(values) else 0.0


def draw_null(
    spec: Spec,
    shares: Sequence[float],
    sample: Sequence[Any],
    n: int,
    draws: int,
    rng: np.random.Generator,
) -> dict[str, float]:
    if not len(sample) or n <= 0:
        return {"psi": 0.0, "ks": 0.0}
    idx = assign_bins(spec, sample)
    numbers = to_numbers(sample) if spec["kind"] == CONTINUOUS else None
    bins = count_bins(spec)
    psis, kss = [], []
    for _ in range(draws):
        pick = rng.integers(0, len(sample), n)
        psis.append(measure_psi(shares, share_bins(idx[pick], bins)))
        if numbers is not None:
            kss.append(measure_ks(numbers, numbers[pick]))
    return {"psi": quantile_95(psis), "ks": quantile_95(kss)}
