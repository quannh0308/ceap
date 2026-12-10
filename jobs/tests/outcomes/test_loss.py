from datetime import date

from pyspark.sql import SparkSession

from ceap_jobs.outcomes.job import measure_loss
from tests.outcomes.conftest import build_action, build_frames, build_gap, collect_by_gap

AS_OF = date(2026, 12, 2)


def test_loss_marks_held_payments_and_carries_amount_and_fraud(spark: SparkSession) -> None:
    gaps = [build_gap(g, program="fraud-check") for g in ("held", "missed", "control")]
    actions = [
        build_action("held", kind="hold"),
        build_action("missed", kind="none"),
        build_action("control", arm="holdout", kind="none"),
    ]
    frames = build_frames(spark, gaps, actions, [])
    payments = spark.createDataFrame(
        [("s-held", 900.0, True), ("s-missed", 500.0, True), ("s-control", 70.0, False)],
        "subject string, amount double, fraud_confirmed boolean",
    )
    rows = collect_by_gap(measure_loss(frames[0], frames[1], payments, AS_OF))
    assert rows["held"]["success"] and rows["held"]["fraud_confirmed"]
    assert not rows["missed"]["success"] and rows["missed"]["amount"] == 500.0
    assert rows["control"]["arm"] == "holdout" and rows["control"]["fraud_confirmed"] is False
    assert all(r["final"] for r in rows.values())
