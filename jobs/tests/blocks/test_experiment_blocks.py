import json
from typing import Any

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.blocks import experiment, run
from tests.blocks.test_run import FakeS3
from tests.brain.test_outcome import card_spec, make_rows, write_card

SETUP = "executions/x1/setup/output.json"


def context(spark: SparkSession, cap: float, spent: float = 0.0, trials: int = 2) -> run.Context:
    proposed = card_spec("o_exp")
    live = dict(proposed) | {"categories": ["use_chip"]}
    setup = {
        "compiledProposed": {"purpose": "classify", "brain": proposed},
        "compiledLive": {"purpose": "classify", "brain": live},
        "capUsd": cap,
        "costSoFar": spent,
        "maxTrials": trials,
    }
    s3 = FakeS3()
    s3.objects[SETUP] = json.dumps({"data": setup}).encode()
    flow = {"recipeId": "exp", "recipeVersion": 2, "runId": "x1", "flow": "experiment"}
    argv = ["--flow_input", json.dumps(flow), "--block", "trial", "--carry", "{}"]
    argv += ["--output_key", "o", "--artifacts_bucket", "b", "--catalog", "local"]
    ctx = run.Context(flow, "trial", {"setup": SETUP}, "b", s3, None, run.parse_args(argv))
    ctx.spark, ctx.flex = spark, True
    return ctx


@pytest.fixture(scope="module")
def table(spark: SparkSession) -> None:
    write_card(spark, make_rows(4_000), "o_exp")


def test_the_live_and_trial_sides_read_their_own_columns() -> None:
    names = [
        "r_amount",
        "c_use_chip",
        "c_mcc",
        "t_hour",
        "h_n_7d",
        "h_sum_amount_7d",
        "h_distinct_mcc_7d",
    ]
    spec = card_spec("o_exp")
    assert experiment.columns_of(names, spec) == names
    live = dict(spec) | {"categories": ["use_chip"], "distinct": []}
    assert experiment.columns_of(names, live) == [
        n for n in names if n not in ("c_mcc", "h_distinct_mcc_7d")
    ]
    union = experiment.union_spec(live, spec)
    assert union["categories"] == ["mcc", "use_chip"] and union["name"].endswith("-trial")


def test_trials_run_under_the_cap_on_the_same_rows(spark: SparkSession, table: None) -> None:
    pytest.importorskip("xgboost")
    out = experiment.run_trial(context(spark, cap=2.0))
    trials = out.data["trials"]
    assert [t["trial"] for t in trials] == [1, 2] and not out.data["refused"]
    assert all(t["live"] == out.data["liveSetting"]["value"] for t in trials)
    assert "c_mcc" in out.data["trialColumns"] and "c_mcc" not in out.data["liveSetting"]["columns"]
    assert out.data["costSoFar"] == pytest.approx(out.cost) and out.data["capUsd"] == 2.0


def test_an_overspend_refuses_the_next_trial(spark: SparkSession, table: None) -> None:
    pytest.importorskip("xgboost")
    out = experiment.run_trial(context(spark, cap=0.01, spent=0.009))
    assert out.data["trials"] == [] and out.data["refused"].startswith("trial 1 refused")
    assert out.data["costSoFar"] > 0.009


def test_an_experiment_needs_column_label_recipes(spark: SparkSession) -> None:
    ctx = context(spark, cap=2.0)
    setup: dict[str, Any] = json.loads(ctx.s3.objects[SETUP])  # type: ignore[attr-defined]
    setup["data"]["compiledLive"] = {"purpose": "forecast"}
    ctx.s3.objects[SETUP] = json.dumps(setup).encode()  # type: ignore[attr-defined]
    with pytest.raises(run.BlockError, match="column-label"):
        experiment.run_trial(ctx)


def test_a_forecast_trial_gap_is_above_0_only_when_every_fold_resample_favours_it() -> None:
    import numpy as np

    from ceap_jobs.blocks.experiment import fold_gain_low
    from ceap_jobs.find.forecast.model import Folds

    rng = np.random.default_rng(1)
    actual = [rng.uniform(10, 20, (4, 24)) for _ in range(8)]
    base = [a + rng.normal(0, 4, a.shape) for a in actual]

    def folds(noise: float) -> dict[str, Folds]:
        model = [a + rng.normal(0, noise, a.shape) for a in actual]
        return {"1-7": Folds(actual, model, base), "8-14": Folds(actual, model, base)}

    live = folds(2.0)
    assert fold_gain_low(folds(0.5), live) > 0
    assert fold_gain_low(live, live) == 0
    assert fold_gain_low(folds(3.0), live) < 0
