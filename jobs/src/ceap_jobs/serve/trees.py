"""Scores a trees.json file the way the Go event scorer reads it
(services/internal/models/registry), so a batch row and the same row sent as an event get the
same score: each split compares float32 values, a missing value takes the tree's default side,
leaf values are summed as float32 onto the base margin, and the sum goes through the logistic."""

from __future__ import annotations

import json
import math
from dataclasses import dataclass
from typing import Any

import numpy as np
from numpy.typing import NDArray


@dataclass
class Tree:
    left: NDArray[Any]
    right: NDArray[Any]
    feature: NDArray[Any]
    threshold: NDArray[Any]
    threshold32: NDArray[Any]
    miss_left: NDArray[Any]


@dataclass
class Ensemble:
    trees: list[Tree]
    base_margin: float
    features: list[str]


class TreesError(ValueError):
    pass


def load(raw: bytes) -> Ensemble:
    doc = json.loads(raw)
    learner = doc["learner"]
    param = learner["learner_model_param"]
    if int(param.get("num_class") or 0) > 1:
        raise TreesError(
            "the trees are multi-class; a multi-class version scores on SageMaker Batch Transform"
        )
    base = float(str(param["base_score"]).strip("[]"))
    if not 0 < base < 1:
        raise TreesError(f"base_score {base} is not between 0 and 1")
    trees = []
    for t in learner["gradient_booster"]["model"]["trees"]:
        cond = np.asarray(t["split_conditions"], dtype=np.float64)
        trees.append(
            Tree(
                left=np.asarray(t["left_children"], dtype=np.int64),
                right=np.asarray(t["right_children"], dtype=np.int64),
                feature=np.asarray(t["split_indices"], dtype=np.int64),
                threshold=cond,
                threshold32=cond.astype(np.float32),
                miss_left=np.asarray(t["default_left"], dtype=np.int64),
            )
        )
    return Ensemble(trees, math.log(base / (1 - base)), list(learner["feature_names"]))


def walk(tree: Tree, x32: NDArray[Any], missing: NDArray[Any]) -> NDArray[Any]:
    rows = np.arange(x32.shape[0])
    node = np.zeros(x32.shape[0], dtype=np.int64)
    while True:
        inner = tree.left[node] != -1
        if not inner.any():
            return tree.threshold[node]
        idx = rows[inner]
        n = node[inner]
        f = tree.feature[n]
        v = x32[idx, f]
        gone = missing[idx, f]
        go_left = np.where(gone, tree.miss_left[n] == 1, v < tree.threshold32[n])
        node[inner] = np.where(go_left, tree.left[n], tree.right[n])


def predict(e: Ensemble, x: NDArray[Any]) -> NDArray[Any]:
    """The chance of each row of x, whose columns are e.features in order."""
    x = np.asarray(x, dtype=np.float64)
    missing = np.isnan(x)
    x32 = x.astype(np.float32)
    margin = np.full(x.shape[0], e.base_margin, dtype=np.float64)
    for t in e.trees:
        margin += walk(t, x32, missing).astype(np.float32).astype(np.float64)
    out: NDArray[Any] = 1.0 / (1.0 + np.exp(-margin))
    return out


def interp(calibrator: dict[str, Any], score: NDArray[Any]) -> NDArray[Any]:
    """The chance numpy's interp gives, as the Go calibrator reads it; with no blocks the chance is
    the score."""
    if not calibrator.get("x"):
        return np.asarray(score, dtype=np.float64)
    return np.asarray(np.interp(score, calibrator["x"], calibrator["y"]), dtype=np.float64)
