import json
from datetime import date, datetime, timedelta
from typing import Any

import pytest
from hypothesis import HealthCheck, given, settings
from hypothesis import strategies as st
from pyspark.sql import SparkSession

from ceap_jobs.features.job import (
    FeatureError,
    attach_labels,
    build_features,
    drop_pii,
    export_training_csv,
    join_as_of,
    parse_args,
    parse_feature_joins,
    render_feature_joins,
    render_features,
    write_features,
)
from tests.features.olist import PROGRAM, load_olist

ACTIONS = "action_id string, run_id string, gap_id string, subject string, action_time timestamp"
EVENTS = "subject string, event_time timestamp, x double"
T0 = datetime(2026, 1, 1)
RUN_DAY = date(2019, 1, 1)


class FakeS3:
    def __init__(self) -> None:
        self.puts: list[dict[str, Any]] = []

    def put_object(self, **kwargs: Any) -> None:
        self.puts.append(kwargs)


@pytest.fixture(scope="module")
def olist(spark: SparkSession) -> SparkSession:
    load_olist(spark)
    return spark


def test_join_as_of_uses_only_earlier_events(spark: SparkSession) -> None:
    actions = spark.createDataFrame([("a1", "r", "g", "s", T0)], ACTIONS)
    events = spark.createDataFrame(
        [("s", T0 - timedelta(days=2), 1.0), ("s", T0, 100.0), ("s", T0 + timedelta(1), 9.0)],
        EVENTS,
    )
    row = join_as_of(actions, events).collect()[0]
    assert row["n_events"] == 1
    assert row["avg_x"] == 1.0
    assert row["days_since_last"] == 2.0


def test_join_as_of_accepts_timestamps_without_time_zone(spark: SparkSession) -> None:
    actions = spark.createDataFrame(
        [("a1", "r", "g", "s", T0)], ACTIONS.replace("timestamp", "timestamp_ntz")
    )
    events = spark.createDataFrame(
        [("s", T0 - timedelta(days=3), 2.0)], EVENTS.replace("timestamp", "timestamp_ntz")
    )
    row = join_as_of(actions, events).collect()[0]
    assert (row["n_events"], row["days_since_last"]) == (1, 3.0)


def test_attach_labels_keeps_treated_final_rows_only(spark: SparkSession) -> None:
    features = spark.createDataFrame(
        [("r", "g1"), ("r", "g2"), ("r", "g3")], "run_id string, gap_id string"
    )
    outcomes = spark.createDataFrame(
        [
            ("r", "g1", "treated", True, True),
            ("r", "g2", "holdout", True, True),
            ("r", "g3", "treated", False, False),
        ],
        "run_id string, gap_id string, arm string, success boolean, final boolean",
    )
    rows = attach_labels(features, outcomes).collect()
    assert [(r["gap_id"], r["label"]) for r in rows] == [("g1", 1)]


def test_drop_pii_removes_raw_and_averaged_columns(spark: SparkSession) -> None:
    df = spark.createDataFrame([(1.0, 2.0, 3.0)], "email double, avg_email double, x double")
    assert drop_pii(df, {"email"}).columns == ["x"]


def test_render_features_needs_subject_and_time(olist: SparkSession) -> None:
    bad = PROGRAM.__class__(
        **{**PROGRAM.__dict__, "features_sql": "SELECT 1 AS x FROM {{dataset}}"}
    )
    with pytest.raises(FeatureError, match="bad_features_sql"):
        render_features(olist, bad, RUN_DAY)


def test_build_features_on_the_olist_fixture(olist: SparkSession) -> None:
    features = build_features(olist, PROGRAM, RUN_DAY)
    rows = features.collect()
    assert len(rows) > 500
    assert all(
        r["last_event_time"] is None or r["last_event_time"] < r["action_time"] for r in rows
    )
    assert all(r["action_time"] < datetime(2019, 1, 1) for r in rows)
    assert {"avg_delay_days", "label", "day"} <= set(features.columns)
    assert "customer_id" not in features.columns


def test_write_features_records_cutoff_and_versions(olist: SparkSession) -> None:
    s3 = FakeS3()
    manifest = write_features(olist, s3, "bucket", PROGRAM, RUN_DAY)
    keys = [put["Key"].rsplit("/", 1)[-1] for put in s3.puts]
    body = json.loads(s3.puts[-1]["Body"])
    assert s3.puts[-1]["Key"] == "features/review-request/2019-01-01/manifest.json"
    assert body["cutoff"] == "2019-01-01T00:00:00+00:00"
    assert body["dataset_versions"] == {"olist_fixture": 3}
    assert body["rows"] == manifest.rows > 0
    recipe = body["recipe"]
    assert recipe["path"] == "sagemaker" and recipe["data"][0]["dataset"] == "olist_fixture"
    assert "holdout (control group)" in recipe["label"]["bias"]
    split = recipe["split"]
    assert split["train"]["rows"] + split["calibration"]["rows"] + split["test"]["rows"] > 500
    assert body["trust"]["checks"] and 0 < body["trust"]["baseRate"] < 1
    if body["checks"]["state"] == "passed":
        assert keys == ["train.csv", "calibration.csv", "validation.csv", "manifest.json"]
        assert s3.puts[0]["Body"].decode().splitlines()[0].count(",") == 5
    else:
        assert keys == ["manifest.json"] and body["checks"]["reason"].startswith("failed")


def test_export_stops_on_too_few_labels(olist: SparkSession) -> None:
    s3 = FakeS3()
    few = build_features(olist, PROGRAM, RUN_DAY).limit(20)
    out = export_training_csv(s3, "bucket", "p", few)
    assert out["checks"]["state"] == "no_labels" and "need 500" in out["checks"]["reason"]
    assert s3.puts == []


def test_parse_args_reads_the_pii_list() -> None:
    args = parse_args(
        [
            "--program",
            "review-request",
            "--dataset",
            "d",
            "--features_sql",
            "q",
            "--artifacts_bucket",
            "b",
            "--pii",
            "a,b",
        ]
    )
    assert args.pii == "a,b"


offsets = st.lists(st.integers(min_value=-5, max_value=5), min_size=1, max_size=6)


@settings(
    max_examples=15, deadline=None, suppress_health_check=[HealthCheck.function_scoped_fixture]
)
@given(action_days=offsets, event_days=offsets)
def test_no_feature_row_uses_an_event_at_or_after_its_action(
    spark: SparkSession, action_days: list[int], event_days: list[int]
) -> None:
    actions = spark.createDataFrame(
        [(f"a{i}", "r", f"g{i}", "s", T0 + timedelta(days=d)) for i, d in enumerate(action_days)],
        ACTIONS,
    )
    events = spark.createDataFrame(
        [("s", T0 + timedelta(days=d), float(d)) for d in event_days], EVENTS
    )
    for row in join_as_of(actions, events).collect():
        earlier = [d for d in event_days if T0 + timedelta(days=d) < row["action_time"]]
        assert row["n_events"] == len(earlier)
        assert row["last_event_time"] is None or row["last_event_time"] < row["action_time"]


def test_feature_joins_read_only_the_recorded_version(spark: SparkSession) -> None:
    p = PROGRAM.__class__(
        **{**PROGRAM.__dict__, "joins": {"items": "m33_items"}, "join_versions": {"items": 2}}
    )
    rows = [("o1", 1), ("o1", 2), ("o2", 2), ("o2", 1)]
    df = spark.createDataFrame(rows, "order_id string, _dataset_version int")
    df.writeTo(p.table("ds_m33_items")).using("iceberg").createOrReplace()
    sql = render_feature_joins(spark, p, "SELECT count(*) n FROM {{dataset:items}}")
    assert spark.sql(sql).collect()[0]["n"] == 2


def test_parse_feature_joins_accepts_both_forms() -> None:
    joins, versions = parse_feature_joins({"a": "x", "b": {"dataset": "y", "version": 3}})
    assert joins == {"a": "x", "b": "y"}
    assert versions == {"b": 3}
