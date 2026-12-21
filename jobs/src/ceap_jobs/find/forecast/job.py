import argparse
import json
from dataclasses import replace
from datetime import date, timedelta

import pandas as pd
from pyspark.sql import Column, DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.find.common import (
    CUBE_SUFFIX,
    NAMESPACE,
    VERSION,
    Run,
    StateTable,
    open_session,
    parse_run,
    read_grain,
    record_run,
    write_finder,
)
from ceap_jobs.find.forecast.model import (
    FOLDS,
    MAX_LAG_DAYS,
    MAX_TRAIN_ROWS,
    MIN_WEEKS,
    PEAK_DAYS,
    Trainer,
    forecast,
    train_xgboost,
)
from ceap_jobs.find.forecast.panel import (
    GRAINS,
    build_panel,
    is_calendar_day,
    pick_grain,
    steady_series,
    top_share,
)

FINDER = "forecast"
REPLAY = "forecast_replay"
ZONE_SHARE = 0.95
ZONE_DAYS = 365
MAX_DAYS = 3650
NO_TIME = "No forecast: this data has no time column."
NO_CALENDAR = "No forecast: the time column counts steps, not calendar days."
TAIL_SHARE = 0.2
TAIL_DAYS = 28
NO_STEADY = "No forecast: no reading is kept on most days and stays above zero."
PRESENCE = 0.9
NEGATIVE = 0.05


def complete_end(daily: dict[str, float]) -> str:
    """complete_end is the last day the data is whole: trailing days under TAIL_SHARE of the
    median of the TAIL_DAYS before them are a ragged tail, such as late rows after an export,
    and a forecast judged on them would be judged on missing data."""
    days = sorted(daily)
    end = len(days) - 1
    while end >= TAIL_DAYS:
        before = sorted(daily[d] for d in days[end - TAIL_DAYS : end])
        if daily[days[end]] >= TAIL_SHARE * before[len(before) // 2]:
            break
        end -= 1
    return days[max(end, 0)]


def grains_of(spark: SparkSession, run: Run) -> set[str]:
    cube = spark.table(f"{run.catalog}.{NAMESPACE}.ds_{run.dataset}{CUBE_SUFFIX}")
    rows = cube.where(sf.col(VERSION) == run.version).select("grain").distinct().collect()
    return {str(r["grain"]) for r in rows}


def sum_of(keys: list[str], *names: str) -> Column:
    key = next((k for k in keys if k in names), None)
    key = key or next((k for k in keys if any(n in k for n in names)), None)
    return sf.col("sums")[key] if key else sf.lit(None).cast("double")


def measure_columns(grain: str, keys: list[str]) -> list[Column]:
    if grain == "place_hour_day":
        seconds = sf.coalesce(sf.col("sums")["_duration"], sf.col("sums")["duration_minutes"] * 60)
        return [sum_of(keys, "distance").alias("distance"), seconds.alias("seconds")]
    if grain == "day":
        return [sum_of(keys, "amount").alias("amount")]
    if grain == "element_day" and keys:
        return [(sf.col("sums")[keys[0]] / sf.col("counts")[keys[0]]).alias("value")]
    return []


def series_column(grain: str) -> Column:
    by = {
        "place_hour_day": sf.col("place"),
        "hour_level": sf.col("kind"),
        "element_day": sf.col("kind"),
    }
    return by.get(grain, sf.lit("all"))


def pick_zones(cells: DataFrame, end: date, share: float = ZONE_SHARE) -> list[str]:
    recent = cells.where(sf.col("day") > (end - timedelta(days=ZONE_DAYS)).isoformat())
    totals = recent.groupBy("series").agg(sf.sum("rows").alias("rows")).collect()
    return top_share({str(r["series"]): float(r["rows"]) for r in totals}, share)


def replay_origin(argv: list[str]) -> date | None:
    """replay_origin is the last day a replay knows: the forecast starts the day after, on data
    that already holds what happened, so the forecast can be read against it."""
    parser = argparse.ArgumentParser(prog=f"ceap-{REPLAY}")
    parser.add_argument("--origin", default="")
    args, _ = parser.parse_known_args(argv)
    return date.fromisoformat(args.origin) if args.origin not in ("", "-") else None


def read_cells(
    spark: SparkSession,
    run: Run,
    grain: str,
    origin: date | None = None,
    zone_share: float = ZONE_SHARE,
) -> pd.DataFrame | str:
    spec = GRAINS[grain]
    cells = read_grain(spark, run, grain)
    if spec.per_day == 24:
        cells = cells.where(sf.col("hour").between(0, 23))
    if origin is not None:
        cells = cells.where(sf.col("day") <= origin.isoformat())
    last = cells.agg(sf.max("day")).first()
    if last is None or last[0] is None:
        return NO_TIME
    if not is_calendar_day(str(last[0])):
        return NO_CALENDAR
    since = date.fromisoformat(str(last[0])) - timedelta(days=90)
    recent = cells.where(sf.col("day") > since.isoformat())
    daily = recent.groupBy("day").agg(sf.sum("rows").alias("rows")).collect()
    end_day = complete_end({str(r["day"]): float(r["rows"] or 0) for r in daily})
    if end_day != str(last[0]):
        print(json.dumps({"ragged_tail": {"from": end_day, "to": str(last[0])}}))
    cells = cells.where(sf.col("day") <= end_day)
    end = date.fromisoformat(end_day)
    first = cells.select(sf.map_keys("sums").alias("k")).first()
    keys = [str(k) for k in (first["k"] if first else [])]
    hour = sf.col("hour") if spec.per_day == 24 else sf.lit(0)
    cells = cells.select(
        "day",
        hour.alias("hour"),
        series_column(grain).alias("series"),
        sf.col("rows").cast("double").alias("rows"),
        *measure_columns(grain, keys),
    )
    width = 1
    if grain == "place_hour_day":
        zones = pick_zones(cells, end, zone_share)
        cells, width = cells.where(sf.col("series").isin(zones)), len(zones)
    elif spec.total:
        width = cells.select("series").distinct().count() + 1
    window = min(MAX_DAYS, max(PEAK_DAYS, MAX_TRAIN_ROWS // (width * spec.per_day)))
    days = window + 7 * FOLDS + MAX_LAG_DAYS
    cells = cells.where(sf.col("day") > (end - timedelta(days=days + 1)).isoformat())
    return cells.toPandas()


def run(
    argv: list[str],
    db: StateTable,
    spark: SparkSession | None = None,
    train: Trainer = train_xgboost,
) -> int:
    run_, args = parse_run(argv, FINDER)
    origin = replay_origin(argv)
    if origin is not None:
        run_ = replace(run_, finder=REPLAY)
    session = spark or open_session(run_, args)
    grain = pick_grain(grains_of(session, run_))
    cells = read_cells(session, run_, grain, origin) if grain else NO_TIME
    if isinstance(cells, str) or grain is None:
        record_run(db, run_, None, 0, str(cells))
        return 0
    if grain == "element_day":
        cells = cells[cells["series"].isin(steady_series(cells, PRESENCE, NEGATIVE))]
        if cells.empty:
            record_run(db, run_, None, 0, NO_STEADY)
            return 0
    panel = build_panel(cells, grain)
    if panel.weeks < MIN_WEEKS:
        weeks = f"No forecast: needs {MIN_WEEKS} weeks of data, this has {panel.weeks:.1f}."
        record_run(db, run_, None, 0, weeks)
        return 0
    outcome = forecast(panel, train)
    rows = write_finder(session, session.createDataFrame(outcome.rows), run_, outcome.judge)
    record_run(db, run_, outcome.judge, rows)
    report = {"grain": grain, "series": len(panel.series), "weeks": round(panel.weeks, 1)}
    print(json.dumps({**report, "gains": outcome.gains, "methods": outcome.methods, "rows": rows}))
    return rows
