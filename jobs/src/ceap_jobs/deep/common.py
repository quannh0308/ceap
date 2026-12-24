import hashlib
import json
from typing import Any

import numpy as np
import pandas as pd
from numpy.typing import NDArray

from ceap_jobs.trust.bins import BINS, CALIBRATION_BINS, Cells, judge_cells

TRAIN, CALIBRATION, TEST = "train", "calibration", "test"
CUTS = (0.6, 0.8)
CALIBRATION_BLOCKS = 1000
TOO_GOOD_AUC = 0.99
SEARCH = (
    {"max_depth": 6, "eta": 0.1, "num_round": 400},
    {"max_depth": 4, "eta": 0.1, "num_round": 400},
    {"max_depth": 8, "eta": 0.1, "num_round": 400},
    {"max_depth": 6, "eta": 0.05, "num_round": 600},
    {"max_depth": 6, "eta": 0.2, "num_round": 200},
    {"max_depth": 4, "eta": 0.05, "num_round": 600},
    {"max_depth": 8, "eta": 0.05, "num_round": 600},
    {"max_depth": 5, "eta": 0.15, "num_round": 300},
)
BASE = {"objective": "binary:logistic", "tree_method": "hist", "eval_metric": "aucpr", "seed": 7}


def make_row_id(key: str, at: float) -> str:
    return hashlib.sha256(f"{key}|{at!r}".encode()).hexdigest()


def split_windows(times: NDArray[Any]) -> NDArray[Any]:
    cuts = np.quantile(times, list(CUTS), method="inverted_cdf")
    return np.where(times < cuts[0], TRAIN, np.where(times < cuts[1], CALIBRATION, TEST))


def weighted_ap(score: NDArray[Any], y: NDArray[Any], w: NDArray[Any]) -> float:
    order = np.argsort(-score, kind="stable")
    ys, ws = y[order], w[order]
    hits, seen = np.cumsum(ws * ys), np.cumsum(ws)
    total = hits[-1] if len(hits) else 0.0
    return float(np.sum(ws * ys * hits / seen) / total) if total else 0.0


def fit_isotonic(score: NDArray[Any], y: NDArray[Any], w: NDArray[Any]) -> dict[str, Any]:
    edges = np.unique(np.quantile(score, np.linspace(0, 1, CALIBRATION_BLOCKS + 1)[1:-1]))
    block = np.searchsorted(edges, score, side="right")
    size = len(edges) + 1
    blocks = [
        [float(a), float(b), float(c)]
        for a, b, c in zip(
            np.bincount(block, weights=w * score, minlength=size),
            np.bincount(block, weights=w * y, minlength=size),
            np.bincount(block, weights=w, minlength=size),
            strict=True,
        )
        if c > 0
    ]
    merged: list[list[float]] = []
    for b in blocks:
        merged.append(b)
        while len(merged) > 1 and merged[-2][1] / merged[-2][2] >= merged[-1][1] / merged[-1][2]:
            x2, y2, n2 = merged.pop()
            merged[-1] = [merged[-1][0] + x2, merged[-1][1] + y2, merged[-1][2] + n2]
    return {
        "method": "isotonic",
        "x": [m[0] / m[2] for m in merged],
        "y": [m[1] / m[2] for m in merged],
    }


def calibrate(calibrator: dict[str, Any], raw: NDArray[Any]) -> NDArray[Any]:
    return np.asarray(np.interp(raw, calibrator["x"], calibrator["y"]), dtype=float)


def find_edges(values: NDArray[Any], count: int) -> list[float]:
    if not len(values):
        return []
    picked = np.quantile(values, [i / count for i in range(1, count)], method="inverted_cdf")
    return sorted({float(v) for v in picked if np.isfinite(v)})


def bin_of(values: NDArray[Any], edges: list[float]) -> NDArray[Any]:
    if not edges:
        return np.zeros(len(values), dtype=int)
    filled = np.where(np.isnan(values), -1e300, values)
    return np.searchsorted(np.asarray(edges), filled, side="right")


def mixed_edges(values: NDArray[Any], labels: NDArray[Any]) -> list[float]:
    rows = find_edges(values, BINS // 2)
    pos = find_edges(values[labels == 1], BINS // 2)
    return sorted(set(rows) | set(pos))


def build_cells(test: pd.DataFrame) -> Cells:
    score, rule = test["score"].to_numpy(float), test["rule"].to_numpy(float)
    chance, label = test["chance"].to_numpy(float), test["label"].to_numpy(int)
    frame = pd.DataFrame(
        {
            "mb": bin_of(score, mixed_edges(score, label)),
            "rb": bin_of(rule, mixed_edges(rule, label)),
            "cb": bin_of(chance, find_edges(chance, CALIBRATION_BINS)),
            "label": label,
            "chance": chance,
            "chance_sq": chance**2,
        }
    )
    cells = (
        frame.groupby(["mb", "rb", "cb"])
        .agg(
            p=("label", "sum"), n=("label", "size"), c=("chance", "mean"), c2=("chance_sq", "mean")
        )
        .reset_index()
    )
    return Cells(
        model=cells["mb"].to_numpy(int),
        rule=cells["rb"].to_numpy(int),
        positives=cells["p"].to_numpy(float),
        negatives=(cells["n"] - cells["p"]).to_numpy(float),
        chance=cells["c"].to_numpy(float),
        chance_sq=cells["c2"].to_numpy(float),
        chance_bin=cells["cb"].to_numpy(int),
    )


def judge(test: pd.DataFrame, draws: int = 1000) -> dict[str, Any]:
    judged = judge_cells(build_cells(test), draws=draws)
    if judged.get("auc", 0) >= TOO_GOOD_AUC:
        judged = judged | {"passed": False, "tooGood": True}
    return judged


def to_json(value: Any) -> str:
    return json.dumps(value, default=float, sort_keys=True)
