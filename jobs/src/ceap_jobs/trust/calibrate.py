import math
from collections.abc import Sequence
from typing import Any

import numpy as np

PLATT_BELOW = 1000
BINS = 10
EPSILON = 1e-6
Calibrator = dict[str, Any]


def measure_brier(chances: Sequence[float], labels: Sequence[int]) -> float:
    if not chances:
        return 0.0
    return sum((p - y) ** 2 for p, y in zip(chances, labels, strict=True)) / len(chances)


def split_bins(chances: Sequence[float], bins: int = BINS) -> list[list[int]]:
    order = sorted(range(len(chances)), key=lambda i: (chances[i], i))
    count = min(bins, len(order))
    return [order[k * len(order) // count : (k + 1) * len(order) // count] for k in range(count)]


def build_reliability(
    chances: Sequence[float], labels: Sequence[int], bins: int = BINS
) -> list[dict[str, Any]]:
    table = []
    for part in split_bins(chances, bins):
        table.append(
            {
                "predicted": round(sum(chances[i] for i in part) / len(part), 4),
                "observed": round(sum(labels[i] for i in part) / len(part), 4),
                "examples": len(part),
            }
        )
    return table


def fit_isotonic(chances: Sequence[float], labels: Sequence[int]) -> Calibrator:
    order = sorted(range(len(chances)), key=lambda i: (chances[i], i))
    blocks: list[list[float]] = []
    for i in order:
        blocks.append([chances[i], float(labels[i]), 1.0])
        while len(blocks) > 1 and blocks[-2][1] / blocks[-2][2] >= blocks[-1][1] / blocks[-1][2]:
            x, y, n = blocks.pop()
            blocks[-1] = [blocks[-1][0] + x, blocks[-1][1] + y, blocks[-1][2] + n]
    xs = [round(b[0] / b[2], 6) for b in blocks]
    ys = [round(b[1] / b[2], 6) for b in blocks]
    return {"method": "isotonic", "x": xs, "y": ys}


def to_logit(p: float) -> float:
    q = min(max(p, EPSILON), 1 - EPSILON)
    return math.log(q / (1 - q))


def fit_platt(chances: Sequence[float], labels: Sequence[int], rounds: int = 50) -> Calibrator:
    z = np.asarray([to_logit(p) for p in chances], float)
    x = np.column_stack([z, np.ones_like(z)])
    y = np.asarray(labels, float)
    w = np.zeros(2)
    for _ in range(rounds):
        p = 1 / (1 + np.exp(-(x @ w)))
        hessian = x.T @ (x * (p * (1 - p))[:, None]) + EPSILON * np.eye(2)
        w -= np.linalg.solve(hessian, x.T @ (p - y))
    return {"method": "platt", "a": round(float(w[0]), 6), "b": round(float(w[1]), 6)}


def fit_calibration(chances: Sequence[float], labels: Sequence[int], test_rows: int) -> Calibrator:
    if test_rows < PLATT_BELOW:
        return fit_platt(chances, labels)
    return fit_isotonic(chances, labels)


def apply_calibration(calibrator: Calibrator, chances: Sequence[float]) -> list[float]:
    if calibrator["method"] == "platt":
        a, b = calibrator["a"], calibrator["b"]
        return [1 / (1 + math.exp(-(a * to_logit(p) + b))) for p in chances]
    return [float(v) for v in np.interp(chances, calibrator["x"], calibrator["y"])]
