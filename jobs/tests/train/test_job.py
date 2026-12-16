import io
import json
from datetime import datetime, timedelta
from typing import Any

import pytest
from hypothesis import given
from hypothesis import strategies as st

from ceap_jobs.train.job import (
    Metrics,
    TrainError,
    decide_promotion,
    evaluate_candidate,
    format_xgboost_csv,
    run,
    score_auc,
    score_rule_order,
    split_by_time,
    value_at_budget,
)

T0 = datetime(2026, 1, 1)
SCORED = {
    "p/train.csv": "1,0.9\n0,0.1\n",
    "p/score/validation.csv": "1,0.9\n0,0.1\n1,0.8\n0,0.2\n",
    "p/score/calibration.csv": "1,0.9\n0,0.1\n1,0.7\n0,0.3\n",
}
ARGS = ["--artifacts_bucket", "b", "--prefix", "p", "--k", "2", "--code_version", "abc1234"]
ARGS += ["--hyperparameters", '{"seed": "7", "eta": "0.1", "objective": "binary:logistic"}']
ARGS += ["--model_key", "models/m/3/booster.json", "--trees_key", "models/m/3/trees.json"]


class FakeBooster:
    feature_names: list[str] = []

    def __init__(self, scores: dict[float, float] | None = None) -> None:
        self.booster = self
        self.scores = scores or {}

    def __call__(self, rows: list[list[float]]) -> list[float]:
        return [self.scores.get(r[0], r[0]) for r in rows]

    def save(self) -> bytes:
        return b"booster"

    def save_raw(self, raw_format: str) -> bytes:
        return json.dumps({"format": raw_format, "names": self.feature_names}).encode()


def fake_learn(booster: FakeBooster, seen: list[Any] | None = None) -> Any:
    def learn(x: Any, y: Any, params: Any, names: Any) -> tuple[FakeBooster, dict[str, float]]:
        if seen is not None:
            seen.append((x, y, params, names))
        return booster, {}

    return learn


class FakeS3:
    def __init__(self, files: dict[str, str]) -> None:
        self.files = files

    def put_object(self, **kwargs: Any) -> None:
        self.files[kwargs["Key"]] = kwargs["Body"].decode()

    def get_object(self, **kwargs: Any) -> dict[str, Any]:
        return {"Body": io.BytesIO(self.files[kwargs["Key"]].encode())}


def build_rows(n: int, days: int = 100) -> list[dict[str, Any]]:
    return [
        {"action_id": f"a{i}", "action_time": T0 + timedelta(days=i * days / n), "label": i % 2}
        for i in range(n)
    ]


def test_split_by_time_keeps_the_latest_fifth_when_all_rows_share_one_window() -> None:
    rows = [
        {"action_time": T0 + timedelta(minutes=i), "action_id": f"a{i:04d}", "label": i % 2}
        for i in range(600)
    ]
    train, validation = split_by_time(list(reversed(rows)))
    assert (len(train), len(validation)) == (480, 120)
    assert max(r["action_time"] for r in train) < min(r["action_time"] for r in validation)


def test_split_by_time_keeps_the_last_28_days_for_validation() -> None:
    train, validation = split_by_time(build_rows(600) + [{"action_time": T0, "label": None}])
    assert len(train) + len(validation) == 600
    assert max(r["action_time"] for r in train) < min(r["action_time"] for r in validation)
    last = max(r["action_time"] for r in validation)
    assert all(last - r["action_time"] < timedelta(days=28) for r in validation)


def test_split_by_time_needs_500_labels() -> None:
    with pytest.raises(TrainError, match="not_enough_labels"):
        split_by_time(build_rows(499))


@pytest.mark.parametrize(
    ("scores", "labels", "k", "want"),
    [
        ([0.9, 0.1, 0.8, 0.2], [1, 0, 0, 1], 2, 0.5),
        ([0.9, 0.1, 0.8, 0.2], [1, 0, 1, 0], 2, 1.0),
        ([0.5, 0.5], [0, 1], 1, 0.0),
        ([0.1], [1], 0, 0.0),
    ],
)
def test_value_at_budget(scores: list[float], labels: list[int], k: int, want: float) -> None:
    assert value_at_budget(scores, labels, k) == want


def test_rule_order_keeps_the_input_order() -> None:
    assert score_rule_order([{}, {}, {}]) == [3.0, 2.0, 1.0]


def test_score_auc() -> None:
    assert score_auc([0.1, 0.9], [0, 1]) == 1.0
    assert score_auc([0.1, 0.9], [1, 1]) == 0.5


def test_evaluate_candidate_uses_the_same_rows_and_k() -> None:
    m = evaluate_candidate([0.9, 0.1, 0.8], [3, 2, 1], [1, 0, 1], 2, replay_auc=0.7)
    assert (m.k, m.value_at_budget, m.champion_value, m.gain_at_budget) == (2, 1.0, 0.5, 1.0)
    assert m.replay_auc == 0.7
    with pytest.raises(TrainError, match="bad_scores"):
        evaluate_candidate([0.1], [1, 2], [1], 1)


def test_evaluate_candidate_without_champion_value() -> None:
    assert evaluate_candidate([0.9], [1], [0], 1).gain_at_budget == 0.0


def build_metrics(gain: float) -> Metrics:
    return Metrics(20, 0.3, 0.3, gain, 0.3, 0.7)


@pytest.mark.parametrize(
    ("gain", "want"), [(0.019, "rejected"), (0.02, "champion"), (0.5, "champion")]
)
def test_decide_promotion_at_and_around_min_gain(gain: float, want: str) -> None:
    assert decide_promotion(build_metrics(gain), 0.02).status == want


@given(min_gain=st.floats(0, 1), gap=st.floats(1e-9, 1))
def test_gain_below_the_bar_is_never_promoted(min_gain: float, gap: float) -> None:
    assert decide_promotion(build_metrics(min_gain - gap), min_gain).status == "rejected"


def test_format_xgboost_csv_puts_the_label_first() -> None:
    assert format_xgboost_csv([{"label": 1, "x": 2.5, "y": None}], ["x", "y"]) == "1,2.5,0\n"


def test_run_writes_model_and_metrics() -> None:
    files = {**SCORED, "p/manifest.json": json.dumps({"recipe": {"path": "program"}})}
    s3 = FakeS3(files)
    seen: list[Any] = []
    decision = run([*ARGS, "--draws", "20"], s3, fake_learn(FakeBooster(), seen))
    assert seen[0][:3] == (
        [[0.9], [0.1]],
        [1, 0],
        {"seed": 7, "eta": 0.1, "objective": "binary:logistic"},
    )
    assert decision.status == "champion"
    metrics = json.loads(files["p/metrics.json"])
    assert metrics["value_at_budget"] == 1.0
    model = json.loads(files["p/model.json"])
    assert model["status"] == "champion"
    recipe, trust = json.loads(model["recipe"]), json.loads(model["trust"])
    assert recipe["path"] == "program" and recipe["rule"]["name"] == "the action order"
    assert recipe["seed"] == 7 and "scale_pos_weight" not in recipe["hyperparameters"]
    assert recipe["code"] == {
        "gitSha": "abc1234",
        "xgboost": recipe["code"]["xgboost"],
        "python": recipe["code"]["python"],
        "numpy": recipe["code"]["numpy"],
    }
    assert trust["calibrationMethod"] == "platt" and trust["calibrationAfter"] <= 0.05
    assert set(trust["intervals"]) == {"auc", "aucGap", "gainAtTop"}


def test_run_rejects_a_model_whose_chances_stay_off() -> None:
    files = dict(SCORED) | {"p/manifest.json": "{}"}
    flat = FakeBooster({0.9: 0.5, 0.1: 0.5, 0.7: 0.5, 0.3: 0.5})
    files["p/score/validation.csv"] = "1,0.8\n0,0.2\n1,0.81\n0,0.21\n"
    decision = run([*ARGS, "--draws", "20"], FakeS3(files), fake_learn(flat))
    assert decision.status == "rejected" and "calibration error" in decision.reason


def test_run_writes_the_booster_and_the_trees_the_go_scorer_reads() -> None:
    files = {
        **SCORED,
        "p/manifest.json": json.dumps({"columns": ["subject", "avg_amount", "label", "n_events"]}),
    }
    seen: list[Any] = []
    run(ARGS, FakeS3(files), fake_learn(FakeBooster(), seen))
    assert seen[0][3] == ["avg_amount", "n_events"]
    assert files["models/m/3/booster.json"] == "booster"
    trees = json.loads(files["models/m/3/trees.json"])
    assert trees == {"format": "json", "names": ["avg_amount", "n_events"]}


def test_run_reads_inputs_from_given_keys_and_writes_under_the_prefix() -> None:
    files = {
        "src/t": SCORED["p/train.csv"],
        "src/v": SCORED["p/score/validation.csv"],
        "src/c": SCORED["p/score/calibration.csv"],
        "src/m": json.dumps({"columns": ["avg_amount"]}),
    }
    argv = [*ARGS, "--train_key", "src/t", "--validation_key", "src/v"]
    argv += ["--calibration_key", "src/c", "--manifest_key", "src/m", "--draws", "20"]
    assert run(argv, FakeS3(files), fake_learn(FakeBooster())).status == "champion"
    assert "p/metrics.json" in files and "models/m/3/trees.json" in files
