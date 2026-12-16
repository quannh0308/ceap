from datetime import date, datetime, timedelta
from typing import Any

import pytest
from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.outcomes.job import OutcomeError, measure_answered
from ceap_jobs.outcomes.replay import (
    RESULT_SCHEMA,
    ReplayProgram,
    fit_replay_model,
    read_orders,
    replay_results,
    write_results,
)
from tests.outcomes.conftest import ACTION_SCHEMA, GAP_SCHEMA, RUN
from tests.outcomes.test_replay import FIXTURE, assign_arm

PROGRAM = ReplayProgram(
    "review-request", "olist_fixture", "order_id", catalog="local", namespace="replay_fixture"
)
RUN_DAY = date(2019, 1, 1)
EXECUTED = datetime(2019, 1, 1, 9)
SHARE = 0.1
SPLIT_ORDERS = (
    "order_id string, order_purchase_timestamp timestamp, order_delivered_customer_date timestamp"
)


def load_dataset(spark: SparkSession) -> None:
    raw = spark.read.option("header", True).csv(str(FIXTURE))
    typed = raw.select(
        "order_id",
        "order_status",
        sf.to_timestamp("order_purchase_timestamp").alias("order_purchase_timestamp"),
        sf.to_timestamp("order_delivered_customer_date").alias("order_delivered_customer_date"),
        sf.col("review_score").cast("bigint").alias("review_score"),
    )
    typed.writeTo(PROGRAM.table("ds_olist_fixture")).using("iceberg").createOrReplace()


def build_live_run(spark: SparkSession) -> tuple[DataFrame, DataFrame]:
    open_orders = (
        spark.table(PROGRAM.table("ds_olist_fixture"))
        .where(sf.col("review_score").isNull() & (sf.col("order_status") == "delivered"))
        .select("order_id")
        .collect()
    )
    gaps, actions = [], []
    for row in open_orders:
        subject = row["order_id"]
        gap_id = f"g-{subject[:12]}"
        gaps.append((RUN, PROGRAM.program, 1, RUN_DAY, gap_id, subject))
        actions.append(build_action(gap_id, subject, assign_arm(PROGRAM.program, subject, SHARE)))
    gap_rows = [(*g, "review_score") for g in gaps]
    spark.createDataFrame(gap_rows, GAP_SCHEMA + ", field string").writeTo(
        PROGRAM.table("gaps")
    ).using("iceberg").createOrReplace()
    with_ids = spark.createDataFrame(actions, ACTION_SCHEMA).withColumn(
        "action_id", sf.concat(sf.lit("a-"), sf.col("gap_id"))
    )
    with_ids.writeTo(PROGRAM.table("actions")).using("iceberg").createOrReplace()
    return spark.table(PROGRAM.table("gaps")), with_ids


def build_action(gap_id: str, subject: str, arm: str) -> tuple[Any, ...]:
    if arm == "holdout":
        return (
            RUN,
            PROGRAM.program,
            gap_id,
            subject,
            "none",
            "held_out",
            False,
            EXECUTED,
            None,
            arm,
        )
    return (
        RUN,
        PROGRAM.program,
        gap_id,
        subject,
        "ask",
        "executed",
        False,
        EXECUTED,
        EXECUTED,
        arm,
    )


def summarize_arms(outcomes: DataFrame) -> dict[str, tuple[int, int]]:
    rows = (
        outcomes.where("final")
        .groupBy("arm")
        .agg(sf.count("*").alias("n"), sf.sum(sf.col("success").cast("int")).alias("k"))
    )
    return {r["arm"]: (r["n"], r["k"]) for r in rows.collect()}


@pytest.fixture(scope="module")
def readout(spark: SparkSession) -> dict[str, Any]:
    load_dataset(spark)
    gaps, actions = build_live_run(spark)
    spark.createDataFrame([], RESULT_SCHEMA).writeTo(PROGRAM.table("results")).using(
        "iceberg"
    ).createOrReplace()
    model = fit_replay_model(read_orders(spark, PROGRAM))
    as_of = RUN_DAY + timedelta(days=15)
    first = replay_results(spark, PROGRAM, model, as_of)
    write_results(spark, first, PROGRAM.table("results"))
    write_results(spark, replay_results(spark, PROGRAM, model, as_of), PROGRAM.table("results"))
    results = spark.table(PROGRAM.table("results"))
    outcomes = measure_answered(gaps.drop("field"), actions, results, as_of)
    return {"model": model, "arms": summarize_arms(outcomes), "results": results, "first": first}


def test_replayed_outcomes_join_on_the_fixture_and_show_an_uplift(readout: dict[str, Any]) -> None:
    arms = readout["arms"]
    (nt, kt), (nh, kh) = arms["treated"], arms["holdout"]
    uplift = kt / nt - kh / nh
    print(
        f"replay AUC {readout['model'].auc:.3f}, treated {kt}/{nt}, "
        f"holdout {kh}/{nh}, uplift {uplift:.3f}"
    )
    assert nh >= 30 and nt >= 30
    assert abs(nh / (nt + nh) - SHARE) < 0.03
    assert uplift > 0.1


def test_replay_reruns_write_no_duplicate_answers(readout: dict[str, Any]) -> None:
    results = readout["results"]
    assert (
        results.count()
        == readout["first"].count()
        == results.select("result_id").distinct().count()
    )
    assert results.where(sf.col("source") != "replay").count() == 0
    held = results.where(sf.col("action_id").isNull()).count()
    assert held < results.count()


def test_read_orders_takes_the_label_from_a_joined_table(spark: SparkSession) -> None:
    program = ReplayProgram(
        "review-reach",
        "split_orders",
        "order_id",
        catalog="local",
        namespace="replay_split",
        label_datasets=("split_customers", "split_reviews"),
    )
    bought = datetime(2018, 1, 1)
    orders = [
        ("o1", bought, bought + timedelta(days=3)),
        ("o2", bought, bought + timedelta(days=9)),
    ]
    spark.createDataFrame(
        orders,
        SPLIT_ORDERS,
    ).writeTo(program.table("ds_split_orders")).using("iceberg").createOrReplace()
    spark.createDataFrame([("c1", "o1")], "customer_id string, order_id string").writeTo(
        program.table("ds_split_customers")
    ).using("iceberg").createOrReplace()
    reviews = [("r1", "o1", 5), ("r2", "o1", 4)]
    review_schema = "review_id string, order_id string, review_score bigint"
    spark.createDataFrame(reviews, review_schema).writeTo(program.table("ds_split_reviews")).using(
        "iceberg"
    ).createOrReplace()
    got = {r["order_id"]: r["review_score"] for r in read_orders(spark, program)}
    assert got == {"o1": 5, "o2": None}


def test_read_orders_without_any_label_column_fails(spark: SparkSession) -> None:
    program = ReplayProgram(
        "review-reach", "split_orders", "order_id", catalog="local", namespace="replay_split"
    )
    spark.createDataFrame(
        [("o1", datetime(2018, 1, 1), datetime(2018, 1, 3))],
        SPLIT_ORDERS,
    ).writeTo(program.table("ds_split_orders")).using("iceberg").createOrReplace()
    with pytest.raises(OutcomeError, match="replay_label_missing"):
        read_orders(spark, program)
