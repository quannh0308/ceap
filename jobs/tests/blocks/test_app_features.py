import json
from typing import Any

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.blocks import app_features, experiment
from ceap_jobs.blocks.run import BlockError
from tests.blocks.test_experiment_blocks import SETUP, context
from tests.brain.test_outcome import make_rows, write_card

APP = {
    "block": "features",
    "app": "amount-bands",
    "sha256": "ab" * 32,
    "entry": "features/job.py",
    "rowsPerWorkerSecond": 5000,
}


class FakeGlue:
    """Plays the block app job: it reads the copy, calls the app function and writes its rows."""

    def __init__(self, s3: Any, fn: Any) -> None:
        self.s3, self.fn = s3, fn
        self.started: list[tuple[str, dict[str, str]]] = []

    def start_job_run(self, JobName: str, Arguments: dict[str, str]) -> dict[str, str]:  # noqa: N803
        self.started.append((JobName, Arguments))
        copy = json.loads(self.s3.objects[Arguments["--in_key"]])
        rows = self.fn(copy["units"])
        self.s3.objects[Arguments["--out_key"]] = json.dumps(
            {"rows": rows, "seconds": 3.0}
        ).encode()
        return {"JobRunId": "jr_1"}

    def get_job_run(self, JobName: str, RunId: str) -> dict[str, Any]:  # noqa: N803
        return {"JobRun": {"JobRunState": "SUCCEEDED", "DPUSeconds": 120.0}}


def bands(units: list[dict[str, Any]]) -> list[dict[str, Any]]:
    return [
        {"unitKey": u["unitKey"], "amount_band": float((u.get("r_amount") or 0) // 50)}
        for u in units
    ]


@pytest.fixture(scope="module")
def table(spark: SparkSession) -> None:
    write_card(spark, make_rows(4_000), "o_exp")


def app_context(
    spark: SparkSession, monkeypatch: pytest.MonkeyPatch, fn: Any
) -> tuple[Any, FakeGlue]:
    ctx = context(spark, cap=2.0, trials=3)
    setup = json.loads(ctx.s3.objects[SETUP])  # type: ignore[attr-defined]
    setup["data"]["app"] = APP
    setup["data"]["compiledLive"] = setup["data"]["compiledProposed"]
    ctx.s3.objects[SETUP] = json.dumps(setup).encode()  # type: ignore[attr-defined]
    glue = FakeGlue(ctx.s3, fn)
    monkeypatch.setattr(app_features, "glue_client", lambda: glue)
    return ctx, glue


def test_a_features_app_trial_adds_its_columns_to_the_live_ones_on_the_same_rows(
    spark: SparkSession, table: None, monkeypatch: pytest.MonkeyPatch
) -> None:
    pytest.importorskip("xgboost")
    ctx, glue = app_context(spark, monkeypatch, bands)
    out = experiment.run_trial(ctx)
    ((_, args),) = glue.started
    copy = ctx.s3.objects[args["--in_key"]].decode()
    assert '"label"' not in copy and "entity_key" not in copy and '"r_amount"' in copy
    assert args["--block"] == "features" and args["--sha256"] == APP["sha256"]
    trials = out.data["trials"]
    assert len(trials) == 1 and trials[0]["settings"]["app"] == "amount-bands"
    assert "r_app_amount_band" in out.data["trialColumns"]
    assert "r_app_amount_band" not in out.data["liveSetting"]["columns"]
    assert (
        out.data["app"]["columns"] == ["r_app_amount_band"] and "features contract" in out.sentence
    )


@pytest.mark.parametrize(
    ("rows", "words"),
    [
        ([{"unitKey": "raw-key", "x": 1.0}], "not in the input"),
        ([{"unitKey": "h1", "arm": "treated"}], "no arm column"),
        ([{"unitKey": "h1", "x": "high"}], "must be a number"),
        ([{"unitKey": "h1", "X Y": 1.0}], "lower-case"),
        ([{"unitKey": "h1", "x": 1.0}, {"unitKey": "h1", "x": 2.0}], "twice"),
        ([{"unitKey": "h1"}], "no column"),
        ({"rows": []}, "no list"),
    ],
)
def test_the_features_contract_check(rows: Any, words: str) -> None:
    with pytest.raises(BlockError, match=words):
        app_features.check_rows(rows, {"h1", "h2"})


def test_a_features_app_reads_numbers_only() -> None:
    cols = [
        "entity_key",
        "label",
        "k_country",
        "r_price",
        "t_hour",
        "c_mcc",
        "h_n_7d",
        "r_app_old",
        "in_population",
    ]
    assert app_features.copy_columns(cols) == ["r_price", "t_hour", "c_mcc", "h_n_7d"]
    by_key, names = app_features.check_rows([{"unitKey": "h1", "band": 2, "gap": None}], {"h1"})
    assert names == ["band", "gap"] and by_key["h1"] == {"band": 2.0, "gap": None}
