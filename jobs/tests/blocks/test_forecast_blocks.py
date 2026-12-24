import json
from datetime import timedelta
from typing import Any

import numpy as np
import pytest
from pyspark.sql import SparkSession

from ceap_jobs.blocks import forecast, run, train
from ceap_jobs.find.forecast import model
from ceap_jobs.find.forecast.panel import build_panel
from tests.blocks.test_run import FakeS3
from tests.find import fixtures
from tests.find.forecast.test_forecast import fixture_cells

DATA = "executions/r1/data/output.json"
SETTINGS = {
    "table": "fxbr",
    "zoneShare": 0.95,
    "lags": {"1-7": [7, 14, 28], "8-14": [14, 21, 28]},
    "calendar": True,
    "holidays": True,
    "measures": ["rides", "speed"],
    "horizonDays": 14,
}


def context(spark: SparkSession, block: str, settings: dict[str, Any], s3: FakeS3) -> run.Context:
    data = {"compiled": {"purpose": "forecast", "forecast": settings}, "dataVersion": 3}
    data["modelPath"] = "models/fx-recipe/4/"
    s3.objects[DATA] = json.dumps({"data": data}).encode()
    flow = {"recipeId": "fx-recipe", "recipeVersion": 1, "runId": "r1", "flow": "train"}
    argv = ["--flow_input", json.dumps(flow), "--block", block, "--carry", "{}"]
    argv += ["--output_key", "o", "--artifacts_bucket", "b", "--catalog", "local"]
    ctx = run.Context(flow, block, {"data": DATA}, "b", s3, None, run.parse_args(argv))
    ctx.spark = spark
    return ctx


@pytest.fixture(scope="module")
def cube(spark: SparkSession) -> None:
    fixtures.load_cube(spark, "local.ceap.ds_fxbr__cube", "cube_place_hour_day")


def test_bands_take_the_recipe_lags_inside_the_horizon() -> None:
    bands = forecast.bands_of(SETTINGS | {"horizonDays": 7, "lags": {"1-7": [7, 21, 28]}})
    assert [(b.name, b.lags) for b in bands] == [("1-7", (7, 21, 28))]
    off = forecast.bands_of(SETTINGS | {"calendar": False, "holidays": False})
    assert not off[0].calendar and not off[1].holidays
    with pytest.raises(run.BlockError, match="reads 3 lags"):
        forecast.bands_of(SETTINGS | {"lags": {"1-7": [7, 14]}})
    with pytest.raises(run.BlockError, match="at least 14 days"):
        forecast.bands_of(SETTINGS | {"lags": {"8-14": [7, 21, 28]}})


def test_calendar_off_zeroes_the_calendar_columns() -> None:
    cells = fixture_cells("cube_place_hour_day", "place_hour_day")
    panel = build_panel(cells, "place_hour_day")
    steps = model.targets(panel.steps - 1, model.BANDS[0], 24)
    band = forecast.bands_of(SETTINGS | {"calendar": False})[0]
    cal = model.calendar(panel, steps, band)
    assert not cal[:3].any()


def test_target_checks_the_weeks_and_names_the_measures(spark: SparkSession, cube: None) -> None:
    out = train.run_target(context(spark, "target", SETTINGS, FakeS3()))
    assert out.data["horizonDays"] == 14 and out.data["weeks"] >= 8
    assert set(out.data["valueStats"]) == {"rides", "speed"}
    with pytest.raises(run.BlockError, match="no lines measure"):
        train.run_target(context(spark, "target", SETTINGS | {"measures": ["lines"]}, FakeS3()))


def test_train_keeps_every_gain_and_score_reloads_the_band_models(
    spark: SparkSession, cube: None
) -> None:
    pytest.importorskip("xgboost")
    s3 = FakeS3()
    out = train.run_train(context(spark, "train", SETTINGS, s3))
    measured = out.data["measured"]
    assert measured["kind"] == "forecast" and measured["main"] == "rides"
    for name in ("rides", "speed"):
        bands = measured["measures"][name]["bands"]
        assert set(bands) == {"1-7", "8-14"}
        for b in bands.values():
            assert set(b) == {"gain", "wape", "baselineWape", "path"}
            assert b["gain"] == pytest.approx(1 - b["wape"] / b["baselineWape"])
    keys = set(out.data["model"])
    assert "models/fx-recipe/4/meta.json" in keys
    assert "models/fx-recipe/4/rides-1-7.json" in keys
    ctx = context(spark, "score", SETTINGS, s3)
    rows = forecast.score_rows(ctx, "models/fx-recipe/4", "fxbr", 3)
    assert set(rows["measure"]) == {"rides", "speed"} and rows["peak"].any()
    assert (rows["low"] <= rows["value"]).all() and (rows["value"] <= rows["high"]).all()
    panel = forecast.train_panel(ctx, SETTINGS)
    fresh = model.fit(panel, "rides", panel.values["rides"], model.BANDS[0], model.train_xgboost)
    saved = model.load_booster(s3.objects["models/fx-recipe/4/rides-1-7.json"])
    steps = model.targets(panel.steps - 1, model.BANDS[0], 24)
    x, _ = model.features(panel, "rides", panel.values["rides"], steps, model.BANDS[0])
    np.testing.assert_allclose(saved(x), fresh(x), rtol=1e-6)


def test_a_measure_that_falls_back_saves_no_band_model(spark: SparkSession, cube: None) -> None:
    s3 = FakeS3()
    out = forecast.run_train(context(spark, "train", SETTINGS, s3), train=mean_trainer)
    assert all(m["method"] == "baseline" for m in out.data["measured"]["measures"].values())
    assert out.data["model"] == ["models/fx-recipe/4/meta.json"]
    meta = json.loads(s3.objects["models/fx-recipe/4/meta.json"])
    assert meta["methods"] == {"rides": "baseline", "speed": "baseline"}
    assert set(meta["spread"]) == {"rides-1-7", "rides-8-14", "speed-1-7", "speed-8-14"}


def mean_trainer(x: Any, y: Any, w: Any, t: Any) -> model.Predictor:
    return lambda rows: np.zeros(rows.shape[0])


def test_a_practice_train_writes_its_forecast_at_the_origin_to_the_replay_table(
    spark: SparkSession, cube: None
) -> None:
    pytest.importorskip("xgboost")
    s3 = FakeS3()
    ctx = context(spark, "train", SETTINGS, s3)
    panel = forecast.train_panel(ctx, SETTINGS)
    last = panel.time(panel.steps - 1).date()
    origin = (last - timedelta(days=14)).isoformat()
    data = json.loads(s3.objects[DATA])
    data["data"]["newModel"] = 4
    s3.objects[DATA] = json.dumps(data).encode()
    ctx.flow |= {"mode": "practice", "origin": origin}
    out = forecast.run_train(ctx)
    practice = out.data["practiceForecast"]
    assert practice["runId"] == "fx-recipe-m4" and practice["origin"].startswith(origin)
    assert practice["table"] == "ds_fxbr__find_forecast_replay" and practice["rows"] > 0
    rows = spark.table("local.ceap.ds_fxbr__find_forecast_replay").where("run_id = 'fx-recipe-m4'")
    assert rows.count() == practice["rows"]
    assert {str(r[0])[:10] for r in rows.select("origin").distinct().collect()} == {origin}
    assert rows.where("peak").count() > 0
    ctx.flow |= {"recipeId": "fx-other"}
    other = forecast.run_train(ctx).data["practiceForecast"]
    table = spark.table("local.ceap.ds_fxbr__find_forecast_replay")
    kept = {r[0]: r[1] for r in table.groupBy("run_id").count().collect()}
    assert kept["fx-recipe-m4"] == practice["rows"] and kept["fx-other-m4"] == other["rows"]
    ctx.flow |= {"mode": "run"}
    assert "practiceForecast" not in forecast.run_train(ctx).data


def test_a_band_score_keeps_the_backtest_totals_and_their_range() -> None:
    import numpy as np

    from ceap_jobs.blocks.forecast import band_score
    from ceap_jobs.find.forecast.model import Folds

    actual = np.array([[1.0, 2.0, 3.0], [1.0, 1.0, 1.0]])
    model = np.array([[1.0, 2.0, 2.0], [1.0, 2.0, 1.0]])
    base = np.array([[2.0, 2.0, 2.0], [2.0, 2.0, 2.0]])
    score = band_score(Folds([actual], [model], [base]))
    path = score["path"]
    assert path["actual"] == [2.0, 3.0, 4.0]
    assert path["forecast"] == [2.0, 4.0, 3.0]
    assert path["baseline"] == [4.0, 4.0, 4.0]
    assert all(
        lo <= f <= hi for lo, f, hi in zip(path["low"], path["forecast"], path["high"], strict=True)
    )
