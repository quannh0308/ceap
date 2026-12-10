import json
import math
import struct
from collections.abc import Mapping, Sequence
from dataclasses import dataclass
from typing import Any

FRAUD_FEATURES = (
    "avg_amount",
    "avg_old_balance_orig",
    "avg_new_balance_orig",
    "avg_old_balance_dest",
    "avg_new_balance_dest",
    "avg_is_transfer",
    "avg_is_cash_out",
)


@dataclass(frozen=True)
class Tree:
    left: list[int]
    right: list[int]
    feature: list[int]
    threshold: list[float]
    miss_left: list[int]


@dataclass(frozen=True)
class Ensemble:
    trees: list[Tree]
    base_score: float
    features: list[str]


def to_float32(value: float) -> float:
    result: float = struct.unpack("f", struct.pack("f", value))[0]
    return result


def load_ensemble(text: str) -> Ensemble:
    learner = json.loads(text)["learner"]
    trees = [
        Tree(
            t["left_children"],
            t["right_children"],
            t["split_indices"],
            t["split_conditions"],
            t["default_left"],
        )
        for t in learner["gradient_booster"]["model"]["trees"]
    ]
    base = float(learner["learner_model_param"]["base_score"])
    return Ensemble(trees, base, list(learner["feature_names"]))


def walk_tree(tree: Tree, values: Sequence[float]) -> float:
    node = 0
    while tree.left[node] != -1:
        v = values[tree.feature[node]]
        if math.isnan(v):
            node = tree.left[node] if tree.miss_left[node] else tree.right[node]
        elif to_float32(v) < to_float32(tree.threshold[node]):
            node = tree.left[node]
        else:
            node = tree.right[node]
    return tree.threshold[node]


def predict_row(e: Ensemble, row: Mapping[str, float]) -> float:
    values = [float(row.get(name, math.nan)) for name in e.features]
    margin = math.log(e.base_score / (1 - e.base_score))
    for tree in e.trees:
        margin += to_float32(walk_tree(tree, values))
    return 1 / (1 + math.exp(-margin))


def build_paysim_features(row: Mapping[str, str]) -> dict[str, float]:
    return {
        "avg_amount": float(row["amount"]),
        "avg_old_balance_orig": float(row["oldbalanceOrg"]),
        "avg_new_balance_orig": float(row["newbalanceOrig"]),
        "avg_old_balance_dest": float(row["oldbalanceDest"]),
        "avg_new_balance_dest": float(row["newbalanceDest"]),
        "avg_is_transfer": 1.0 if row["type"] == "TRANSFER" else 0.0,
        "avg_is_cash_out": 1.0 if row["type"] == "CASH_OUT" else 0.0,
    }


def build_tree(nodes: Sequence[tuple[int, int, int, float, int]]) -> dict[str, list[Any]]:
    return {
        "left_children": [n[0] for n in nodes],
        "right_children": [n[1] for n in nodes],
        "split_indices": [n[2] for n in nodes],
        "split_conditions": [n[3] for n in nodes],
        "default_left": [n[4] for n in nodes],
    }


def build_fixture_model() -> dict[str, Any]:
    leaf = -1
    trees = [
        build_tree(
            [
                (1, 2, 2, 1.0, 0),
                (3, 4, 0, 100000.0, 0),
                (leaf, leaf, 0, -1.5, 0),
                (leaf, leaf, 0, 0.8, 0),
                (leaf, leaf, 0, 3.0, 0),
            ]
        ),
        build_tree(
            [
                (1, 2, 5, 0.5, 0),
                (3, 4, 6, 0.5, 0),
                (leaf, leaf, 0, 0.9, 0),
                (leaf, leaf, 0, -1.0, 0),
                (leaf, leaf, 0, 0.4, 0),
            ]
        ),
        build_tree([(1, 2, 3, 1.0, 1), (leaf, leaf, 0, 0.5, 0), (leaf, leaf, 0, -0.3, 0)]),
    ]
    return {
        "learner": {
            "feature_names": list(FRAUD_FEATURES),
            "learner_model_param": {"base_score": "1E-1"},
            "gradient_booster": {"model": {"trees": trees}},
        }
    }


def export_trees(booster: Any, features: Sequence[str]) -> str:
    booster.feature_names = list(features)
    raw: bytes = booster.save_raw(raw_format="json")
    return raw.decode()
