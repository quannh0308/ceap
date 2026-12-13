from datetime import date, datetime

from pyspark.sql import SparkSession

from ceap_jobs.outcomes.job import measure_outcome_query
from tests.outcomes.conftest import (
    ACTION_SCHEMA,
    GAP_SCHEMA,
    build_action,
    build_gap,
    collect_by_gap,
)

RECEIPT_SCHEMA = (
    "program string, gap_id string, kind string, value string, source string, captured_at timestamp"
)
AS_OF = date(2026, 12, 2)


def test_outcome_query_measures_sent_treated_and_every_control(spark: SparkSession) -> None:
    ids = ("sent", "skipped", "unknown", "control")
    gaps = spark.createDataFrame([build_gap(g, program="win-back") for g in ids], GAP_SCHEMA)
    actions = spark.createDataFrame(
        [
            build_action(g, kind="hand_off", arm="holdout" if g == "control" else "treated")
            for g in ids
        ],
        ACTION_SCHEMA,
    )
    at = datetime(2026, 12, 1, 10)
    results = spark.createDataFrame(
        [
            ("win-back", "sent", "hand_off", "sent", "executor", at),
            ("win-back", "skipped", "hand_off", "skipped", "executor", at),
        ],
        RECEIPT_SCHEMA,
    )
    answers = spark.createDataFrame(
        [
            ("s-sent", True, 120.0),
            ("s-skipped", True, 80.0),
            ("s-unknown", True, 1.0),
            ("s-control", False, 0.0),
        ],
        "subject string, succeeded boolean, value double",
    )
    rows = collect_by_gap(measure_outcome_query(gaps, actions, results, answers, 0, AS_OF))
    assert set(rows) == {"sent", "control"}
    assert rows["sent"]["success"] and rows["sent"]["amount"] == 120.0 and rows["sent"]["final"]
    assert rows["control"]["arm"] == "holdout" and not rows["control"]["success"]


def test_outcome_query_waits_for_the_window(spark: SparkSession) -> None:
    gaps = spark.createDataFrame([build_gap("control", program="win-back")], GAP_SCHEMA)
    actions = spark.createDataFrame(
        [build_action("control", kind="hand_off", arm="holdout")], ACTION_SCHEMA
    )
    results = spark.createDataFrame([], RECEIPT_SCHEMA)
    answers = spark.createDataFrame([("s-control", True)], "subject string, succeeded boolean")
    rows = collect_by_gap(measure_outcome_query(gaps, actions, results, answers, 30, AS_OF))
    assert (
        rows["control"]["success"]
        and not rows["control"]["final"]
        and rows["control"]["amount"] is None
    )
