import csv
from datetime import date

from pyspark.sql import SparkSession

from ceap_jobs.gaps.job import (
    find_gaps,
    publish_online_decisions,
    render_gap_sql,
    snapshot_dataset,
)
from tests.gaps.conftest import FIXTURES, ingest_fixture, template_dir

DAY = date(2026, 1, 1)


def payment_key(row: dict[str, str]) -> str:
    return f"{row['step']}-{row['nameOrig']}-{round(float(row['amount']) * 100)}"


def expected_keys() -> set[str]:
    with (FIXTURES / "paysim.csv").open(encoding="utf-8") as f:
        rows = list(csv.DictReader(f))
    return {
        payment_key(r)
        for r in rows
        if r["type"] in ("TRANSFER", "CASH_OUT") and int(r["step"]) < 24
    }


def find_fraud_gaps(spark: SparkSession, decisions: str) -> set[str]:
    view = snapshot_dataset(spark, ingest_fixture(spark, "paysim"), 1, DAY)
    sql = (template_dir("fraud-check") / "gaps.sql").read_text(encoding="utf-8")
    gaps = find_gaps(spark, render_gap_sql(sql, view, DAY, decisions), "fraud-check", [])
    return {r["subject"] for r in gaps.collect()}


def test_fraud_gaps_are_the_day_transfers_keyed_like_the_scorer(spark: SparkSession) -> None:
    decisions = publish_online_decisions(spark, "local.ceap.no_such_actions", "fraud-check")
    got = find_fraud_gaps(spark, decisions)
    assert got
    assert got == expected_keys()


def test_fraud_gaps_skip_payments_with_an_online_decision(spark: SparkSession) -> None:
    decided = sorted(expected_keys())[0]
    rows = [
        ("online-2026-01-01", "fraud-check", decided),
        ("run-1", "fraud-check", sorted(expected_keys())[1]),
        ("online-2026-01-01", "other", sorted(expected_keys())[2]),
    ]
    spark.createDataFrame(
        rows, "run_id string, program string, subject string"
    ).createOrReplaceTempView("fraud_actions")
    got = find_fraud_gaps(spark, publish_online_decisions(spark, "fraud_actions", "fraud-check"))
    assert got == expected_keys() - {decided}
