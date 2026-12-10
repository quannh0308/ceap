import csv
import json
import math
import os
from pathlib import Path
from typing import Any

import pytest

from ceap_jobs.train.trees import (
    FRAUD_FEATURES,
    build_fixture_model,
    build_paysim_features,
    build_tree,
    export_trees,
    load_ensemble,
    predict_row,
)

FIXTURES = Path(__file__).resolve().parents[3] / "fixtures"
MODEL_FILE = FIXTURES / "fraud_model.json"
GOLDEN_FILE = FIXTURES / "fraud_scores.json"


def two_tree_model() -> str:
    trees = [
        build_tree([(1, 2, 0, 10.0, 1), (-1, -1, 0, 1.0, 0), (-1, -1, 0, -1.0, 0)]),
        build_tree([(1, 2, 1, 0.5, 0), (-1, -1, 0, 0.25, 0), (-1, -1, 0, 0.5, 0)]),
    ]
    learner = {
        "feature_names": ["a", "b"],
        "learner_model_param": {"base_score": "5E-1"},
        "gradient_booster": {"model": {"trees": trees}},
    }
    return json.dumps({"learner": learner})


@pytest.mark.parametrize(
    ("row", "margin"),
    [
        ({"a": 5.0, "b": 0.0}, 1.25),
        ({"a": 10.0, "b": 1.0}, -0.5),
        ({"b": 1.0}, 1.5),
        ({"a": 20.0}, -0.5),
    ],
)
def test_predict_row_sums_leaves_and_applies_the_logistic(
    row: dict[str, float], margin: float
) -> None:
    score = predict_row(load_ensemble(two_tree_model()), row)
    assert score == pytest.approx(1 / (1 + math.exp(-margin)))


def read_golden_rows() -> list[list[float]]:
    e = load_ensemble(MODEL_FILE.read_text())
    with (FIXTURES / "paysim.csv").open() as f:
        out = []
        for raw in csv.DictReader(f):
            features = build_paysim_features(raw)
            out.append([*(features[n] for n in FRAUD_FEATURES), predict_row(e, features)])
    return out


def test_fixture_model_file_is_the_builder_output() -> None:
    assert json.loads(MODEL_FILE.read_text()) == build_fixture_model()


def test_golden_scores_match_the_python_model() -> None:
    rows = read_golden_rows()
    if os.environ.get("CEAP_WRITE_GOLDEN") == "1":
        GOLDEN_FILE.write_text(json.dumps({"features": list(FRAUD_FEATURES), "rows": rows}) + "\n")
    golden = json.loads(GOLDEN_FILE.read_text())
    assert golden["features"] == list(FRAUD_FEATURES)
    assert len(golden["rows"]) == len(rows) == 5000
    assert all(g == pytest.approx(r, abs=1e-6) for g, r in zip(golden["rows"], rows, strict=True))
    held = [r[-1] for r in rows if r[-1] >= 0.8]
    assert 0 < len(held) < len(rows)


class FakeBooster:
    feature_names: list[str] | None = None

    def save_raw(self, raw_format: str) -> bytes:
        assert raw_format == "json"
        return json.dumps({"names": self.feature_names}).encode()


def test_export_trees_names_the_features() -> None:
    booster: Any = FakeBooster()
    assert json.loads(export_trees(booster, ["x", "y"])) == {"names": ["x", "y"]}
