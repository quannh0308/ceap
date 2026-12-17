from datetime import datetime, timedelta

import pytest
from pyspark.sql import SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.ingest.sample import (
    ROW_ID,
    WEIGHT,
    choose_time_rule,
    identify_rows,
    pick_grain,
    sample_size,
    share_by_stratum,
    take_stratified,
    take_uniform,
)

MB = 1024 * 1024


@pytest.mark.parametrize(
    ("rows", "want"),
    [(0, 0), (500, 500), (5_000_000, 1_000_000), (100_000_000, 1_000_000)]
    + [(1_000_000_000, 10_000_000), (5_000_000_000, 20_000_000)],
)
def test_sample_size_rule(rows: int, want: int) -> None:
    assert sample_size(rows) == want


def test_each_stratum_gives_at_least_ten_thousand_rows_or_all() -> None:
    shares = share_by_stratum({"2011": 999_000_000, "1970": 3, "2009": 50_000, "x": 0}, 999_050_003)
    assert shares["1970"] == 1.0
    assert shares["2009"] == pytest.approx(10_000 / 50_000)
    assert shares["2011"] == pytest.approx(sample_size(999_050_003) / 999_050_003)
    assert shares["x"] == 1.0


def test_csv_rows_with_equal_values_share_an_identity(spark: SparkSession) -> None:
    df = spark.createDataFrame([("a", 1), ("a", 1), ("b", 2)], ["k", "v"])
    ids = identify_rows(df, "ds", 1, [sf.col("k"), sf.col("v")]).select(ROW_ID).collect()
    assert ids[0][0] == ids[1][0] != ids[2][0]
    other = identify_rows(df, "ds", 2, [sf.col("k"), sf.col("v")]).select(ROW_ID).first()
    assert other is not None and other[0] != ids[0][0]


def test_the_same_version_gives_the_same_weighted_sample(spark: SparkSession) -> None:
    start = datetime(2015, 1, 1)
    rows = [(i, start + timedelta(days=400 * (i % 3))) for i in range(30_000)]
    rows += [(30_000 + i, datetime(1970, 1, 1)) for i in range(5)]
    df = identify_rows(
        spark.createDataFrame(rows, "id long, t timestamp"), "trips", 1, [sf.col("id")]
    )
    stratum = sf.date_trunc("year", sf.col("t"))
    first = take_stratified(df, stratum, len(rows))
    again = take_stratified(df, stratum, len(rows))
    assert sorted(r["id"] for r in first.collect()) == sorted(r["id"] for r in again.collect())
    rare = first.where("t < '2000-01-01'").collect()
    assert len(rare) == 5
    assert {r[WEIGHT] for r in rare} == {1.0}
    total = first.agg(sf.sum(WEIGHT)).first()
    assert total is not None and total[0] == pytest.approx(len(rows))
    assert take_uniform(df, 0).count() == len(rows)


def test_grain_is_the_finest_with_256_mb_partitions() -> None:
    assert pick_grain({"day": 2_000, "month": 66, "year": 6}, 15_000 * MB) == "year"
    assert pick_grain({"day": 30, "month": 1, "year": 1}, 30 * 300 * MB) == "day"
    assert pick_grain({"day": 20_000, "month": 700, "year": 60}, 10_000_000 * MB) == "month"
    assert pick_grain({"day": 1, "month": 1, "year": 1}, MB) is None


def test_time_rule_reads_a_column_that_parses_for_99_percent(spark: SparkSession) -> None:
    start = datetime(2015, 1, 1)
    rows = [(start + timedelta(days=i % 365), None if i % 2 else "x") for i in range(1_000)]
    rows.append((datetime(2090, 1, 1), "late"))
    sample = spark.createDataFrame(rows, "t timestamp, s string")
    rule = choose_time_rule(sample, 3_500 * MB)
    assert (rule.column, rule.grain) == ("t", "month")
    no_time = choose_time_rule(sample.select(sf.lit(None).cast("timestamp").alias("t")), MB)
    assert no_time.column is None
    assert choose_time_rule(sample.select("s"), MB).column is None
