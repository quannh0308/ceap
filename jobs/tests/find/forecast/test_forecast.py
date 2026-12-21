from datetime import date, timedelta
from typing import Any

import numpy as np
import pandas as pd
import pytest
from pyspark.sql import SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.find.common import BODIES, STAMP, finder_table
from ceap_jobs.find.forecast import job, model
from ceap_jobs.find.forecast.holidays import federal_days, holidays_between
from ceap_jobs.find.forecast.panel import (
    Panel,
    Values,
    build_panel,
    pick_grain,
    steady_series,
    top_share,
)
from tests.find import fixtures

ARGS = ["--dataset_version", "3", "--run_id", "r1", "--state_table", "state"]
ARGS += ["--catalog", "local", "--personal_catalog", "localpersonal"]


class Puts:
    def __init__(self) -> None:
        self.items: list[dict[str, Any]] = []

    def put_item(self, **kwargs: Any) -> None:
        self.items.append(kwargs)


def mean_trainer(x: Values, y: Values, w: Values, t: Any) -> model.Predictor:
    """Predicts the 4-week mean: the normalised target is 1."""
    return lambda rows: np.ones(rows.shape[0])


def daily_panel(values: list[float], series: int = 1) -> Panel:
    grid = np.tile(np.array(values, dtype=float), (series, 1))
    return Panel("day", 1, date(2020, 1, 6), tuple(f"s{i}" for i in range(series)), {"count": grid})


def weekly(days: int, seed: int = 1, noise: float = 30.0) -> list[float]:
    rng = np.random.default_rng(seed)
    return [(900.0 if d % 7 < 5 else 600.0) + rng.normal(0, noise) for d in range(days)]


def test_federal_holidays_follow_the_rules_of_the_law() -> None:
    days = federal_days(2015)
    assert date(2015, 7, 3) in days
    assert date(2015, 11, 26) in days
    assert date(2015, 5, 25) in days
    assert date(2015, 6, 19) not in days
    assert date(2021, 6, 18) in federal_days(2021)
    assert holidays_between(date(2015, 12, 30), date(2016, 1, 2)) == {date(2016, 1, 1)}


def test_the_finest_grain_with_time_wins() -> None:
    assert pick_grain({"day", "place_hour_day", "month"}) == "place_hour_day"
    assert pick_grain({"template", "hour_level"}) == "hour_level"
    assert pick_grain({"month", "template"}) is None


def test_zones_holding_95_percent_are_kept() -> None:
    assert top_share({"a": 60, "b": 30, "c": 6, "d": 4}, 0.95) == ["a", "b", "c"]
    assert top_share({"a": 0}, 0.95) == ["a"]


def test_bands_read_only_lags_known_at_the_origin() -> None:
    for band in model.BANDS:
        assert min(band.lags + band.mean + (band.baseline,)) >= band.last


@pytest.mark.parametrize("band", model.BANDS, ids=lambda b: b.name)
def test_no_feature_reads_after_the_origin(band: model.Band) -> None:
    panel = daily_panel(weekly(200), series=2)
    origin = 150
    steps = model.targets(origin, band, panel.per_day)
    known = panel.values["count"][:, : origin + 1]
    future = panel.values["count"].copy()
    future[:, origin + 1 :] = 1e9
    x_known, s_known = model.features(panel, "count", known, steps, band)
    x_full, s_full = model.features(panel, "count", future[:, : origin + 1], steps, band)
    np.testing.assert_array_equal(x_known, x_full)
    np.testing.assert_array_equal(s_known, s_full)
    with pytest.raises(ValueError, match="outside the history"):
        model.read_back(known, steps)


def test_the_baseline_repeats_the_last_observed_week() -> None:
    panel = daily_panel([float(d) for d in range(60)])
    first, second = model.BANDS
    history = panel.values["count"][:, :50]
    assert model.baseline(panel, history, first, model.targets(49, first, 1)).tolist() == [
        list(map(float, range(43, 50)))
    ]
    assert model.baseline(panel, history, second, model.targets(49, second, 1)).tolist() == [
        list(map(float, range(43, 50)))
    ]


def test_wape_gain_is_relative_to_the_baseline() -> None:
    folds = model.Folds(
        [np.array([[10.0, 10.0]])], [np.array([[9.0, 11.0]])], [np.array([[8.0, 12.0]])]
    )
    assert model.gain(folds) == pytest.approx(0.5)


def test_the_backtest_uses_eight_weekly_folds() -> None:
    panel = daily_panel(weekly(200))
    first, second = model.BANDS
    assert len(model.backtest(panel, "count", first, mean_trainer).actual) == 8
    assert len(model.backtest(panel, "count", second, mean_trainer).actual) == 7


def test_a_model_that_beats_the_bar_is_shown_with_intervals() -> None:
    out = model.forecast(daily_panel(weekly(200)), mean_trainer)
    assert out.judge.name == "wape_gain" and out.judge.passed
    assert out.methods == {"count": "xgboost"}
    rows = out.rows
    assert len(rows) == 14 and set(rows["band"]) == {"1-7", "8-14"}
    assert (rows["low"] <= rows["value"]).all() and (rows["value"] <= rows["high"]).all()
    assert rows["at"].min() > rows["origin"].iloc[0]


def test_a_model_below_the_bar_shows_the_baseline_named() -> None:
    out = model.forecast(daily_panel(weekly(200, noise=0.0)), mean_trainer)
    assert not out.judge.passed
    assert set(out.rows["method"]) == {"baseline"}
    assert (out.rows["value"] == out.rows["baseline"]).all()


def test_under_20_weeks_shows_the_baseline_only() -> None:
    out = model.forecast(daily_panel(weekly(13 * 7)), mean_trainer)
    assert out.judge.name == "baseline_only" and not out.judge.passed
    assert set(out.rows["method"]) == {"baseline"}


def fixture_cells(name: str, grain: str) -> pd.DataFrame:
    raw = pd.read_parquet(fixtures.DIR / f"{name}.parquet")
    sums = raw["sums"].map(dict)
    series = {"place_hour_day": raw["place"], "hour_level": raw["kind"]}.get(grain, "all")
    cells = pd.DataFrame({"day": raw["day"], "hour": raw["hour"], "series": series})
    cells["rows"] = raw["rows"].astype(float)
    cells["distance"] = sums.map(lambda m: m.get("trip_distance"))
    cells["seconds"] = sums.map(lambda m: m.get("_duration", 0.0))
    cells["amount"] = sums.map(lambda m: m.get("amount"))
    return cells


def test_trip_peaks_are_busy_and_slow_zone_hours() -> None:
    panel = build_panel(fixture_cells("cube_place_hour_day", "place_hour_day"), "place_hour_day")
    assert set(panel.values) == {"rides", "speed"}
    out = model.forecast(panel, mean_trainer)
    peaks = out.rows[out.rows["peak"] & (out.rows["measure"] == "rides")]
    assert len(peaks) > 0
    assert set(peaks["at"].dt.hour) <= set(range(9, 24))


def test_logs_add_a_total_series() -> None:
    panel = build_panel(fixture_cells("cube_hour_level", "hour_level"), "hour_level")
    assert panel.series == ("ERROR", "INFO", "WARN", "all")
    np.testing.assert_array_equal(panel.values["lines"][3], panel.values["lines"][:3].sum(axis=0))


@pytest.mark.parametrize(
    ("name", "grain", "measures"),
    [
        ("cube_place_hour_day", "place_hour_day", ("rides", "speed")),
        ("cube_day", "day", ("count", "amount")),
    ],
)
def test_xgboost_beats_last_week_on_the_fixtures(
    name: str, grain: str, measures: tuple[str, ...]
) -> None:
    pytest.importorskip("xgboost")
    panel = build_panel(fixture_cells(name, grain), grain)
    out = model.forecast(panel, model.train_xgboost)
    for m in measures:
        assert min(out.gains[m].values()) >= model.BAR, out.gains
    assert out.judge.passed


def load(spark: SparkSession, dataset: str, *names: str) -> None:
    fixtures.load_cube(spark, f"local.ceap.ds_{dataset}__cube", *names)


def test_the_job_writes_the_forecast_and_records_the_run(spark: SparkSession) -> None:
    load(spark, "fxfc", "cube_day")
    puts = Puts()
    rows = job.run(["--dataset_id", "fxfc", *ARGS], puts, spark, mean_trainer)
    table = spark.table(finder_table("local", "fxfc", "forecast"))
    assert rows == 28 == table.count()
    assert table.columns == [n for n, _ in STAMP + BODIES["forecast"]]
    assert {r["measure"] for r in table.select("measure").distinct().collect()} == {
        "count",
        "amount",
    }
    assert '"state": "succeeded"' in puts.items[0]["Item"]["body"]["S"]


def test_the_job_skips_logs_with_too_little_history_for_a_model(spark: SparkSession) -> None:
    load(spark, "fxfl", "cube_hour_level")
    rows = job.run(["--dataset_id", "fxfl", *ARGS], Puts(), spark, mean_trainer)
    methods = spark.table(finder_table("local", "fxfl", "forecast")).select("method").distinct()
    assert rows == 4 * 14 * 24
    assert [r["method"] for r in methods.collect()] == ["baseline"]


def test_the_job_says_why_it_cannot_forecast(spark: SparkSession) -> None:
    short = spark.read.parquet(str(fixtures.DIR / "cube_day.parquet")).orderBy("day").limit(30)
    short.writeTo("local.ceap.ds_fxfs__cube").using("iceberg").createOrReplace()
    puts = Puts()
    assert job.run(["--dataset_id", "fxfs", *ARGS], puts, spark, mean_trainer) == 0
    assert "needs 8 weeks" in puts.items[0]["Item"]["body"]["S"]


def test_a_cube_with_no_time_grain_says_so(spark: SparkSession) -> None:
    month = spark.read.parquet(str(fixtures.DIR / "cube_day.parquet")).limit(5)
    month = month.withColumn("grain", sf.lit("month"))
    month.writeTo("local.ceap.ds_fxfn__cube").using("iceberg").createOrReplace()
    puts = Puts()
    assert job.run(["--dataset_id", "fxfn", *ARGS], puts, spark, mean_trainer) == 0
    assert job.NO_TIME in puts.items[0]["Item"]["body"]["S"]


def test_the_job_forecasts_trip_zones_with_peaks(spark: SparkSession) -> None:
    load(spark, "fxft", "cube_place_hour_day")
    rows = job.run(["--dataset_id", "fxft", *ARGS], Puts(), spark, mean_trainer)
    table = spark.table(finder_table("local", "fxft", "forecast"))
    assert rows == len(fixtures.ZONES) * 14 * 24 * 2
    assert table.where("peak").count() > 0
    assert table.where("measure = 'speed' AND value <= 0").count() == 0


def test_a_replay_forecasts_from_its_origin_into_its_own_table(spark: SparkSession) -> None:
    load(spark, "fxfr", "cube_place_hour_day")
    days = [str(r["day"]) for r in spark.table("local.ceap.ds_fxfr__cube").select("day").collect()]
    origin = date.fromisoformat(max(days)) - timedelta(days=14)
    puts = Puts()
    argv = ["--dataset_id", "fxfr", *ARGS, "--origin", origin.isoformat()]
    rows = job.run(argv, puts, spark, mean_trainer)
    table = spark.table(finder_table("local", "fxfr", job.REPLAY))
    assert rows == table.count() > 0
    assert {str(r["origin"]) for r in table.select("origin").distinct().collect()} == {
        f"{origin.isoformat()} 23:00:00"
    }
    first = (origin + timedelta(days=1)).isoformat()
    assert min(str(r["at"]) for r in table.select("at").collect()) == f"{first} 00:00:00"
    assert not spark.catalog.tableExists(finder_table("local", "fxfr", "forecast"))
    assert "#forecast_replay#r1" in puts.items[0]["Item"]["sk"]["S"]
    assert job.replay_origin(["--origin", "-"]) is None


def test_a_step_index_is_not_a_calendar(spark: SparkSession) -> None:
    steps = spark.read.parquet(str(fixtures.DIR / "cube_day.parquet")).withColumn(
        "day", sf.lit("5")
    )
    steps.writeTo("local.ceap.ds_fxfi__cube").using("iceberg").createOrReplace()
    puts = Puts()
    assert job.run(["--dataset_id", "fxfi", *ARGS], puts, spark, mean_trainer) == 0
    assert job.NO_CALENDAR in puts.items[0]["Item"]["body"]["S"]


def test_a_ragged_tail_after_the_last_whole_day_is_left_out() -> None:
    daily = {f"2020-02-{d:02d}": 6000.0 for d in range(1, 29)}
    daily |= {"2020-01-31": 5900.0, "2020-02-29": 53.0, "2020-03-01": 35.0, "2020-03-13": 2.0}
    assert job.complete_end(daily) == "2020-02-28"
    daily["2020-02-28"] = 1500.0
    assert job.complete_end(daily) == "2020-02-28"
    assert job.complete_end({"2020-01-01": 1.0, "2020-01-02": 0.0}) == "2020-01-02"


def test_the_forecast_keeps_readings_kept_most_days_and_seldom_below_zero() -> None:
    days = [f"2023-01-{d:02d}" for d in range(1, 21)]
    cells = pd.DataFrame(
        [{"day": d, "series": "TMAX", "value": 50.0} for d in days]
        + [{"day": d, "series": "TMIN", "value": -10.0} for d in days]
        + [{"day": d, "series": "WT01", "value": 1.0} for d in days[:5]]
    )
    assert steady_series(cells, 0.9, 0.05) == ["TMAX"]
