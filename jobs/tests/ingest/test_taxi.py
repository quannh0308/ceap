from datetime import date
from pathlib import Path
from typing import Any

from hypothesis import HealthCheck, given, settings
from hypothesis import strategies as st
from pyspark.sql import SparkSession

from ceap_jobs.data.taxi import TAXI_HEADER, generate_taxi_trips
from ceap_jobs.ingest.taxi import (
    TAXI_DATASET,
    build_dataset_item,
    load_taxi_partition,
    parse_args,
    register_taxi_dataset,
)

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


class FakeTable:
    def __init__(self) -> None:
        self.items: list[dict[str, Any]] = []

    def put_item(self, **kwargs: Any) -> Any:
        self.items.append(kwargs)


def test_dataset_item_is_a_ready_version_with_partition_day_as_the_key() -> None:
    item = build_dataset_item(420, 8, "2026-01-01T00:00:00Z", "2026-01-02T03:04:05Z")
    assert item["pk"] == {"S": "DATASET#taxi_trips"}
    assert item["sk"] == {"S": "VERSION#000001"}
    assert item["gsi1pk"] == {"S": "CATALOG#DATASET"}
    assert item["gsi1sk"] == {"S": "taxi_trips#VERSION#000001"}
    assert item["status"] == {"S": "READY"}
    assert item["schemaStatus"] == {"S": "CONFIRMED"}
    assert item["table"] == {"S": "ds_taxi_trips"}
    assert item["rowCount"] == {"N": "420"}
    assert item["createdAt"] == {"S": "2026-01-01T00:00:00Z"}
    assert item["confirmedAt"] == {"S": "2026-01-02T03:04:05Z"}
    schema = item["schema"]["M"]
    assert schema["entityKey"] == {"L": [{"S": "partition_day"}]}
    assert schema["timeColumn"] == {"S": "partition_day"}


def test_register_profiles_the_table_and_writes_the_dataset_record(
    spark: SparkSession, tmp_path: Path
) -> None:
    table, profiles = "local.ceap.taxi_register", "local.ceap.taxi_profiles"
    rows = load_taxi_partition(spark, write_landing(tmp_path / "r.csv", 3), DAY, table)
    db = FakeTable()
    register_taxi_dataset(spark, table, profiles, db, "ceap-test-state")
    names = {
        r.column_name
        for r in spark.table(profiles).where(f"dataset_id = '{TAXI_DATASET}'").collect()
    }
    assert "partition_day" in names
    assert db.items[0]["TableName"] == "ceap-test-state"
    assert db.items[0]["Item"]["rowCount"] == {"N": str(rows)}
    assert db.items[0]["Item"]["createdAt"] == {"S": f"{DAY.isoformat()}T00:00:00Z"}


def test_loaded_rows_carry_the_version_columns_the_gaps_job_snapshots(
    spark: SparkSession, tmp_path: Path
) -> None:
    table = "local.ceap.taxi_versioned"
    columns = "trip_id string, pickup_datetime timestamp, dropoff_datetime timestamp, "
    columns += "passenger_count int, trip_distance double, fare_amount double, "
    columns += "payment_type string, partition_day date"
    spark.sql(f"CREATE TABLE {table} ({columns}) USING iceberg PARTITIONED BY (partition_day)")
    load_taxi_partition(spark, write_landing(tmp_path / "v.csv", 4), DAY, table)
    rows = spark.table(table).collect()
    assert {(r._dataset_version, r._ingest_day) for r in rows} == {(1, DAY)}


def test_parse_args_reads_the_state_table() -> None:
    args = parse_args(
        ["--partition_day", "2026-01-02", "--landing_uri", "s3://x", "--state_table", "t"]
    )
    assert args.state_table == "t"
