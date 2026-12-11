import json
from datetime import date
from pathlib import Path

import pytest
from pyspark.sql import DataFrame, SparkSession

from ceap_jobs.gaps.job import render_gap_sql
from ceap_jobs.gaps.partitions import find_broken_partitions, trailing_median
from ceap_jobs.ingest.taxi import load_taxi_partition

ROOT = Path(__file__).parents[3]
TABLE = "local.ceap.ds_taxi_trips"
RUN_DAY = date(2026, 1, 14)


@pytest.fixture(scope="module")
def taxi(spark: SparkSession) -> str:
    uri = str(ROOT / "fixtures" / "taxi_trips.csv")
    for day in range(1, 15):
        load_taxi_partition(spark, uri, date(2026, 1, day), TABLE)
    return TABLE


def collect(df: DataFrame) -> list[tuple[object, ...]]:
    return sorted(
        tuple(r) for r in df.select("subject", "reason", "rows", "expected_rows").collect()
    )


def test_finds_the_missing_and_the_short_day(spark: SparkSession, taxi: str) -> None:
    gaps = collect(find_broken_partitions(spark, taxi, RUN_DAY))
    assert [(g[0], g[1]) for g in gaps] == [("2026-01-05", "short"), ("2026-01-10", "missing")]
    assert gaps[0][2] == 8
    assert gaps[1][3] is not None and int(str(gaps[1][3])) >= 36


def test_days_before_the_window_only_feed_the_median(spark: SparkSession, taxi: str) -> None:
    gaps = collect(find_broken_partitions(spark, taxi, date(2026, 1, 3), window_days=3))
    assert gaps == []


def test_rerun_gives_the_same_gaps(spark: SparkSession, taxi: str) -> None:
    first = collect(find_broken_partitions(spark, taxi, RUN_DAY))
    assert collect(find_broken_partitions(spark, taxi, RUN_DAY)) == first


def test_program_sql_matches_the_job(spark: SparkSession, taxi: str) -> None:
    sql = (ROOT / "apps" / "data-fix" / "template" / "gaps.sql").read_text(encoding="utf-8")
    df = spark.sql(render_gap_sql(sql, taxi, RUN_DAY))
    assert collect(df) == collect(find_broken_partitions(spark, taxi, RUN_DAY))


def test_trailing_median_uses_the_previous_days(spark: SparkSession) -> None:
    counts = spark.createDataFrame(
        [(date(2026, 1, d), r) for d, r in [(1, 10), (2, 20), (3, 30), (4, 0)]],
        "partition_day date, rows long",
    )
    medians = {r.partition_day.day: r.expected_rows for r in trailing_median(counts, 2).collect()}
    assert medians == {1: None, 2: 10, 3: 10, 4: 20}


def test_program_sql_puts_the_route_fields_in_detail(spark: SparkSession, taxi: str) -> None:
    sql = (ROOT / "apps" / "data-fix" / "template" / "gaps.sql").read_text(encoding="utf-8")
    rows = spark.sql(render_gap_sql(sql, taxi, RUN_DAY)).orderBy("subject").collect()
    details = [json.loads(r.detail) for r in rows]
    assert details[0] == {
        "reason": "short",
        "rows": "8",
        "expected_rows": str(rows[0].expected_rows),
    }
    assert details[1]["reason"] == "missing" and details[1]["rows"] == "0"
