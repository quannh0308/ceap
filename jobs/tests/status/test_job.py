import json
from collections.abc import Iterator
from datetime import datetime
from typing import Any

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.status.job import STATUS_COLUMNS, run
from tests.checks.test_job import FakeDb
from tests.rollup.test_job import write_table

ORDERS = [
    ("o1", "c1", "delivered", "2018-01-01 10:00:00", None),
    ("o2", "c2", "delivered", "2018-02-01 10:00:00", "2018-02-05"),
    ("o3", "c3", "shipped", "2018-03-01 10:00:00", "2018-03-04"),
]


@pytest.fixture(scope="module")
def plan(spark: SparkSession) -> Iterator[dict[str, Any]]:
    write_table(
        spark,
        "s_orders",
        ORDERS,
        ["order_id", "customer_id", "order_status", "bought_at", "delivered_at"],
    )
    write_table(
        spark,
        "s_items",
        [("o1", "p1", 3.0), ("o2", "p1", 4.0), ("o3", "p2", 1.0)],
        ["order_id", "product_id", "price"],
    )
    write_table(spark, "s_reviews", [("r1", "o2", 4)], ["review_id", "order_id", "review_score"])
    actions = "local.ceap.actions"
    spark.sql(f"DROP TABLE IF EXISTS {actions}")
    spark.createDataFrame(
        [("p-1", "campaign-reviews-s-orders", "o1", "chosen", False, datetime(2026, 12, 1))],
        "run_id string, program string, subject string, status string, dry_run boolean, "
        "chosen_at timestamp",
    ).writeTo(actions).using("iceberg").create()
    yield {
        "dataset": "s_orders",
        "table": "status_s_orders",
        "main": {"dataset": "s_orders", "version": 1, "key": "order_id", "columns": ["order_id"]},
        "flags": [{"name": "no_delivered_at", "column": "delivered_at"}],
        "orders": {
            "dataset": "s_orders",
            "version": 1,
            "key": "order_id",
            "person": "customer_id",
            "status": "order_status",
            "done": "delivered",
            "time": "bought_at",
        },
        "lines": {
            "dataset": "s_items",
            "version": 2,
            "key": "order_id",
            "item": "product_id",
            "amount": "price",
        },
        "reviews": {
            "dataset": "s_reviews",
            "version": 1,
            "key": "order_id",
            "score": "review_score",
        },
        "programs": ["campaign-reviews-s-orders"],
    }
    spark.sql(f"DROP TABLE {actions}")


def args(plan: dict[str, Any]) -> list[str]:
    return ["--plan", json.dumps(plan), "--state_table", "t", "--catalog", "local"]


def test_run_writes_one_status_row_per_record(spark: SparkSession, plan: dict[str, Any]) -> None:
    db = FakeDb()
    result = run(args(plan), db, spark)
    rows = {
        r["record_key"]: r.asDict() for r in spark.table("local.ceap.status_s_orders").collect()
    }
    assert set(rows) == {"o1", "o2", "o3"}
    assert rows["o1"]["quality_flags"] == ["no_delivered_at"]
    assert (
        rows["o1"]["next_action"] == "wait"
        and rows["o1"]["campaign"] == "campaign-reviews-s-orders"
    )
    assert rows["o2"]["next_action"] == "none" and rows["o3"]["next_action"] == "none"
    assert all(rows[k]["segment"] for k in rows)
    assert result["rows"] == 3 and result["versions"]["s_items"] == 2
    assert {c["nextAction"]: c["rows"] for c in result["counts"]} == {"wait": 1, "none": 2}
    assert len(result["sample"]) == 3 and set(result["sample"][0]) == set(STATUS_COLUMNS)
    assert json.loads(db.items[("STATUS#s_orders", "RESULT")]["body"]["S"]) == result


def test_run_without_joins_flags_and_masks_keys(spark: SparkSession, plan: dict[str, Any]) -> None:
    bare = {
        "dataset": "s_orders",
        "table": "status_s_orders",
        "main": {**plan["main"], "masked": True},
        "flags": plan["flags"],
        "orders": {**plan["orders"], "time": ""},
        "reviews": plan["reviews"],
    }
    result = run(args(bare), FakeDb(), spark)
    assert {c["nextAction"]: c["rows"] for c in result["counts"]} == {"fix_data": 1, "none": 2}
    assert all(s["record_key"] == "(personal data)" for s in result["sample"])


def test_run_asks_for_a_review_of_an_unreviewed_done_order(
    spark: SparkSession, plan: dict[str, Any]
) -> None:
    result = run(args({**plan, "flags": [], "programs": []}), FakeDb(), spark)
    assert {c["nextAction"]: c["rows"] for c in result["counts"]} == {"ask_review": 1, "none": 2}


def test_run_rejects_a_bad_program_id(plan: dict[str, Any]) -> None:
    with pytest.raises(SystemExit):
        run(args({**plan, "programs": ["Bad Id"]}), FakeDb())


def test_run_joins_the_pinned_risk_and_counts_the_top(
    spark: SparkSession, plan: dict[str, Any]
) -> None:
    old = "record_key string, quality_flags array<string>, segment string, next_action string, "
    old += "last_asked_at timestamp, campaign string, campaign_state string, written_at timestamp"
    spark.createDataFrame([], old).writeTo("local.ceap.status_s_orders").using(
        "iceberg"
    ).createOrReplace()
    spark.createDataFrame(
        [("o1", 0.9, 2), ("o2", 0.1, 2), ("o3", 0.8, 1)],
        "entity_key string, chance double, model_version int",
    ).writeTo("local.ceap.score_s_orders_low_score_risk").using("iceberg").createOrReplace()
    risk = {"table": "score_s_orders_low_score_risk", "version": 2, "topCut": 0.5}
    result = run(args({**plan, "risk": risk}), FakeDb(), spark)
    rows = {r["record_key"]: r["risk"] for r in spark.table("local.ceap.status_s_orders").collect()}
    assert rows == {"o1": 0.9, "o2": 0.1, "o3": None}
    assert result["risk"] == {"scored": 2, "high": 1, "topCut": 0.5}
    with pytest.raises(ValueError, match="not a score table"):
        run(args({**plan, "risk": {**risk, "table": "ds_x;x"}}), FakeDb(), spark)


def test_count_risk_leaves_a_tie_at_the_cut_out(spark: SparkSession) -> None:
    from ceap_jobs.status.job import count_risk

    rows = spark.createDataFrame([(0.1583,), (0.1583,), (0.5982,), (0.07,)], "risk double")
    got = count_risk({"risk": {"topCut": 0.1583}}, rows)
    assert got == {"scored": 4, "high": 1, "topCut": 0.1583}


def test_summarize_scores_watches_only_open_orders_above_the_cut(spark: SparkSession) -> None:
    from ceap_jobs.brain.job import summarize_scores

    data = [(0.1583, False, True, False)] * 18 + [(0.5982, True, False, False)] * 2
    schema = "chance double, open boolean, delivered boolean, reviewed boolean"
    rows = spark.createDataFrame(data, schema)
    got = summarize_scores(rows)
    assert got["topCut"] == 0.1583
    assert (got["open"], got["watch"], got["watchChance"]) == (2, 2, 0.5982)
