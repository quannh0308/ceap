from datetime import date
from pathlib import Path

from hypothesis import HealthCheck, given, settings
from hypothesis import strategies as st
from pyspark.sql import SparkSession

from ceap_jobs.data.taxi import TAXI_HEADER, generate_taxi_trips
from ceap_jobs.ingest.taxi import load_taxi_partition, parse_args

DAY = date(2026, 1, 2)


def write_landing(path: Path, seed: int) -> str:
    rows = generate_taxi_trips(seed, 3, [], [])
    lines = [",".join(TAXI_HEADER)] + [",".join(row) for row in rows]
    path.write_text("\n".join(lines) + "\n", encoding="utf-8")
    return str(path)


def read_sorted(spark: SparkSession, table: str) -> list[tuple[object, ...]]:
    return sorted(tuple(r) for r in spark.table(table).collect())


def test_load_writes_only_the_day(spark: SparkSession, tmp_path: Path) -> None:
    uri = write_landing(tmp_path / "trips.csv", 5)
    rows = load_taxi_partition(spark, uri, DAY, "local.ceap.taxi_one")
    days = {r.partition_day for r in spark.table("local.ceap.taxi_one").collect()}
    assert rows > 30
    assert days == {DAY}


def test_reload_replaces_the_partition(spark: SparkSession, tmp_path: Path) -> None:
    table = "local.ceap.taxi_replace"
    load_taxi_partition(spark, write_landing(tmp_path / "a.csv", 1), DAY, table)
    second = load_taxi_partition(spark, write_landing(tmp_path / "b.csv", 2), DAY, table)
    assert spark.table(table).count() == second


@settings(
    max_examples=4, deadline=None, suppress_health_check=[HealthCheck.function_scoped_fixture]
)
@given(seed=st.integers(min_value=0, max_value=10_000))
def test_double_load_equals_single_load(spark: SparkSession, tmp_path: Path, seed: int) -> None:
    uri = write_landing(tmp_path / f"t{seed}.csv", seed)
    once, twice = f"local.ceap.taxi_once_{seed}", f"local.ceap.taxi_twice_{seed}"
    load_taxi_partition(spark, uri, DAY, once)
    load_taxi_partition(spark, uri, DAY, twice)
    load_taxi_partition(spark, uri, DAY, twice)
    assert read_sorted(spark, once) == read_sorted(spark, twice)


def test_parse_args_reads_day() -> None:
    args = parse_args(["--partition_day", "2026-01-02", "--landing_uri", "s3://x/y.csv"])
    assert args.partition_day == DAY
