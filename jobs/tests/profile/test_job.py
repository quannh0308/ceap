import json
from datetime import datetime
from typing import Any

import pytest
from hypothesis import HealthCheck, given, settings
from hypothesis import strategies as hs
from pyspark.sql import SparkSession
from pyspark.sql import types as st

from ceap_jobs.ingest.job import main as ingest_main
from ceap_jobs.profile.job import (
    ColumnProfile,
    add_charts,
    profile_columns,
    run,
    write_profiles,
    write_summary,
)
from tests.ingest.test_job import FIXTURES


class FakeS3:
    def __init__(self) -> None:
        self.calls: list[dict[str, Any]] = []

    def put_object(self, **kwargs: Any) -> None:
        self.calls.append(kwargs)


def test_profile_columns_counts_and_ranges(spark: SparkSession) -> None:
    rows = [(1, "a", True, "x"), (3, "a", None, "y"), (None, "b", False, "z")]
    df = spark.createDataFrame(rows, "n bigint, s string, b boolean, _hidden string")
    by_name = {p.column_name: p for p in profile_columns(df)}
    assert list(by_name) == ["n", "s", "b"]
    assert by_name["n"] == ColumnProfile(
        "n", "bigint", 3, 1, 2, 2, "1", "3", 2.0, [("1", 1), ("3", 1)]
    )
    assert by_name["s"].top_values == [("a", 2), ("b", 1)]
    assert by_name["s"].mean is None
    assert (by_name["b"].min_value, by_name["b"].max_value) == ("false", "true")


def test_profile_keeps_ten_top_values(spark: SparkSession) -> None:
    df = spark.createDataFrame([(str(i % 15),) for i in range(100)], "v string")
    (profile,) = profile_columns(df)
    assert len(profile.top_values) == 10
    assert profile.distinct_count == 15


def test_profile_of_empty_table(spark: SparkSession) -> None:
    df = spark.createDataFrame([], "v string")
    assert profile_columns(df) == [ColumnProfile("v", "string", 0, 0, 0, 0, None, None, None, [])]


CELL = {
    "bigint": hs.one_of(hs.none(), hs.integers(-(10**6), 10**6)),
    "double": hs.one_of(hs.none(), hs.floats(-1e6, 1e6, allow_nan=False)),
    "string": hs.one_of(hs.none(), hs.sampled_from(["a", "b", "c", ""])),
    "boolean": hs.one_of(hs.none(), hs.booleans()),
}


@hs.composite
def tables(draw: hs.DrawFn) -> tuple[list[str], list[tuple[Any, ...]]]:
    kinds = draw(hs.lists(hs.sampled_from(sorted(CELL)), min_size=1, max_size=6))
    row = hs.tuples(*[CELL[k] for k in kinds])
    return kinds, draw(hs.lists(row, max_size=200))


@settings(
    max_examples=20, deadline=None, suppress_health_check=[HealthCheck.function_scoped_fixture]
)
@given(table=tables())
def test_profile_counts_add_up(
    spark: SparkSession, table: tuple[list[str], list[tuple[Any, ...]]]
) -> None:
    kinds, rows = table
    schema = ", ".join(f"c{n} {kind}" for n, kind in enumerate(kinds))
    for p in profile_columns(spark.createDataFrame(rows, schema)):
        assert p.row_count == len(rows)
        assert p.null_count + p.non_null_count == p.row_count
        assert sum(count for _, count in p.top_values) <= p.non_null_count


def test_write_profiles_replaces_a_rerun(spark: SparkSession) -> None:
    table = "local.ceap.profiles_rerun"
    profile = ColumnProfile("v", "string", 2, 0, 2, 1, "a", "a", None, [("a", 2)])
    write_profiles(spark, [profile], "ds", 1, table)
    write_profiles(spark, [profile, profile], "ds", 1, table)
    write_profiles(spark, [profile], "other", 1, table)
    rows = spark.table(table).where("dataset_id = 'ds'").collect()
    assert sorted(r.ordinal for r in rows) == [1, 2]
    assert rows[0].top_values[0].asDict() == {"value": "a", "count": 2}
    assert isinstance(rows[0].profiled_at, datetime)
    assert spark.table(table).count() == 3
    assert spark.table(table).schema["top_values"].dataType == st.ArrayType(
        st.StructType(
            [st.StructField("value", st.StringType()), st.StructField("count", st.LongType())]
        )
    )


def test_write_summary() -> None:
    s3 = FakeS3()
    write_summary(s3, "s3://bucket/ingest/ds/1/summary.json", 3000, 8)
    (call,) = s3.calls
    assert (call["Bucket"], call["Key"]) == ("bucket", "ingest/ds/1/summary.json")
    assert json.loads(call["Body"]) == {"rowCount": 3000, "columnCount": 8}


def test_run_profiles_the_retail_fixture(spark: SparkSession) -> None:
    base = ["--dataset_id", "retail_profile", "--dataset_version", "1", "--catalog", "local"]
    source = ["--source_uri", str(FIXTURES / "online_retail.csv"), "--format", "csv"]
    assert ingest_main([*base, *source]) == 3000
    s3 = FakeS3()
    run([*base, "--summary_uri", "s3://b/k.json"], s3)
    summary = next(c for c in s3.calls if c["Key"] == "k.json")
    assert json.loads(summary["Body"]) == {"rowCount": 3000, "columnCount": 8}
    kinds = next(c for c in s3.calls if c["Key"] == "kinds.json")
    assert json.loads(kinds["Body"])["table"] == "ds_retail_profile"
    profiles = spark.table("local.ceap.profiles").where("dataset_id = 'retail_profile'")
    description = profiles.where("column_name = 'description'").first()
    assert description is not None
    assert (description.null_count, description.ordinal) == (60, 3)


def test_run_rejects_a_bad_dataset_id() -> None:
    with pytest.raises(SystemExit):
        run(["--dataset_id", "Bad-Id", "--dataset_version", "1"], FakeS3())


def test_histogram_clips_outliers_and_counts_every_row(spark: SparkSession) -> None:
    rows = [(float(i),) for i in range(1, 101)] + [(-5000.0,), (9000.0,), (None,)]
    df = spark.createDataFrame(rows, "price double")
    (p,) = add_charts(df, profile_columns(df))
    hist = json.loads(p.histogram or "{}")
    assert len(hist["counts"]) == 20
    assert hist["below"] >= 1 and hist["above"] >= 1 and hist["empty"] == 1
    assert sum(hist["counts"]) + hist["below"] + hist["above"] + hist["empty"] == 103
    assert p.rows_per_day is None


def test_rows_per_day_for_a_time_column(spark: SparkSession) -> None:
    rows = [
        (datetime(2010, 1, 1, 9),),
        (datetime(2010, 1, 1, 17),),
        (datetime(2010, 1, 3),),
        (None,),
    ]
    df = spark.createDataFrame(rows, "at timestamp")
    (p,) = add_charts(df, profile_columns(df))
    assert json.loads(p.rows_per_day or "[]") == [
        {"day": "2010-01-01", "count": 2},
        {"day": "2010-01-03", "count": 1},
    ]
    assert p.histogram is None


@settings(
    max_examples=15, deadline=None, suppress_health_check=[HealthCheck.function_scoped_fixture]
)
@given(
    hs.lists(hs.one_of(hs.none(), hs.floats(-1e6, 1e6, allow_nan=False)), min_size=1, max_size=40)
)
def test_histogram_buckets_add_up_to_the_row_count(
    spark: SparkSession, values: list[float | None]
) -> None:
    df = spark.createDataFrame([(v,) for v in values], "v double")
    (p,) = add_charts(df, profile_columns(df))
    if p.histogram is None:
        assert all(v is None for v in values)
        return
    hist = json.loads(p.histogram)
    assert sum(hist["counts"]) + hist["below"] + hist["above"] + hist["empty"] == len(values)
