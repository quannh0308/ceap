import json
from typing import Any

import pytest
from hypothesis import HealthCheck, given, settings
from hypothesis import strategies as hs
from pyspark.sql import SparkSession

from ceap_jobs.rollup.job import (
    add_flags,
    build_state,
    check_partitioned,
    check_plan,
    run,
    write_rollup,
)
from tests.checks.test_job import FakeDb

ORDERS = [
    ("o1", "c1", "delivered"),
    ("o2", "c2", "delivered"),
    ("o3", "c3", "shipped"),
    ("o4", "c1", "delivered"),
]
LINES = [
    ("o1", "p1", 10.0),
    ("o1", "p2", 5.0),
    ("o2", "p1", 10.0),
    ("o3", "p3", 7.0),
    ("o4", "p3", 7.0),
]
PEOPLE = [("c1", "u1"), ("c2", "u2"), ("c3", "u3")]
PRODUCTS = [("p1", "bed", 3), ("p2", None, None), ("p3", "toys", 1)]
REVIEWS = [("r1", "o1", 5), ("r2", "o2", 2)]


def write_table(
    spark: SparkSession, name: str, rows: list[tuple[Any, ...]], cols: list[str]
) -> None:
    table = f"local.ceap.ds_{name}"
    spark.sql(f"DROP TABLE IF EXISTS {table}")
    df = spark.createDataFrame(
        [(*r, v) for v in (1, 2) for r in rows], schema=[*cols, "_dataset_version"]
    )
    df.writeTo(table).using("iceberg").create()


@pytest.fixture(scope="module")
def shop(spark: SparkSession) -> dict[str, Any]:
    write_table(spark, "t_orders", ORDERS, ["order_id", "customer_id", "order_status"])
    write_table(spark, "t_items", LINES, ["order_id", "product_id", "price"])
    write_table(spark, "t_people", PEOPLE, ["customer_id", "customer_unique_id"])
    write_table(spark, "t_products", PRODUCTS, ["product_id", "category", "photos"])
    write_table(spark, "t_reviews", REVIEWS, ["review_id", "order_id", "review_score"])
    return {
        "dataset": "t_orders",
        "table": "rollup_t_orders_product",
        "lines": {
            "dataset": "t_items",
            "version": 2,
            "key": "order_id",
            "item": "product_id",
            "amount": "price",
        },
        "orders": {
            "dataset": "t_orders",
            "version": 1,
            "key": "order_id",
            "person": "customer_id",
            "status": "order_status",
            "done": "delivered",
        },
        "people": {
            "dataset": "t_people",
            "version": 2,
            "key": "customer_id",
            "person": "customer_unique_id",
        },
        "products": {
            "dataset": "t_products",
            "version": 1,
            "key": "product_id",
            "category": "category",
            "photos": "photos",
            "columns": ["category", "photos"],
        },
        "reviews": {
            "dataset": "t_reviews",
            "version": 1,
            "key": "order_id",
            "score": "review_score",
        },
        "empty": [{"dataset": "t_products", "version": 1, "columns": ["category", "photos"]}],
    }


def args(plan: dict[str, Any]) -> list[str]:
    return ["--plan", json.dumps(plan), "--state_table", "t", "--catalog", "local"]


def test_run_rolls_up_one_pinned_version_per_table(
    spark: SparkSession, shop: dict[str, Any]
) -> None:
    db = FakeDb()
    state = run(args(shop), db, spark)
    rows = {
        r["product"]: r.asDict()
        for r in spark.table("local.ceap.rollup_t_orders_product").collect()
    }
    assert rows["p1"]["units"] == 2 and rows["p1"]["orders"] == 2 and rows["p1"]["buyers"] == 2
    assert (
        rows["p1"]["revenue"] == 20.0 and rows["p1"]["reviews"] == 2 and rows["p1"]["score"] == 3.5
    )
    assert rows["p1"]["flags"] == [] and rows["p1"]["category"] == "bed"
    assert rows["p2"]["flags"] == ["incomplete"] and rows["p2"]["completeness"] == 0.0
    assert rows["p3"]["reviews"] == 0 and rows["p3"]["no_review_buyers"] == 1
    assert rows["p3"]["flags"] == ["no_review", "few_photos"]
    assert state["rows"] == 3
    assert state["filters"] == {"no_review": 1, "low_score": 0, "few_photos": 1, "incomplete": 1}
    assert state["noReviewPeople"] == 1 and state["noReviewProducts"] == 1
    assert state["buyers"] == 2 and state["fewPhotoPeople"] == 1
    assert state["versions"]["t_items"] == 2 and state["status"] == "ready"
    assert state["emptyRecords"] == {"t_products": 1}
    item = db.items[("ROLLUP#t_orders", "PRODUCT")]
    assert json.loads(item["body"]["S"]) == state
    again = run(args(shop), db, spark)
    assert again["rows"] == 3


def test_run_without_orders_products_or_reviews(spark: SparkSession, shop: dict[str, Any]) -> None:
    plan = {
        "dataset": "t_items",
        "table": "rollup_t_items_product",
        "lines": {**shop["lines"], "person": "order_id"},
    }
    state = run(args(plan), FakeDb(), spark)
    assert state["rows"] == 3
    assert state["filters"] == {"no_review": 0, "low_score": 0, "few_photos": 0, "incomplete": 0}
    assert state["buyers"] == 4 and state["emptyRecords"] == {}


def test_a_one_table_shop_names_each_item_by_its_most_common_description(
    spark: SparkSession,
) -> None:
    lines = [
        ("i1", "85123A", "WHITE HANGING HEART T-LIGHT HOLDER ", 2.55),
        ("i2", "85123A", "WHITE HANGING HEART T-LIGHT HOLDER", 2.55),
        ("i3", "85123A", "CREAM HANGING HEART T-LIGHT HOLDER", 2.95),
        ("i3", "84077", None, 0.29),
    ]
    write_table(spark, "t_retail", lines, ["invoice", "stock_code", "description", "unit_price"])
    table = "local.ceap.rollup_t_retail_product"
    spark.sql(f"DROP TABLE IF EXISTS {table}")
    spark.sql(f"CREATE TABLE {table} (product string, units long) USING iceberg")
    line = {"dataset": "t_retail", "version": 1, "key": "invoice", "item": "stock_code"}
    plan = {
        "dataset": "t_retail",
        "table": "rollup_t_retail_product",
        "lines": {**line, "amount": "unit_price", "person": "invoice", "name": "description"},
    }
    state = run(args(plan), FakeDb(), spark)
    names = {r["product"]: r["name"] for r in spark.table(table).collect()}
    assert names == {"85123A": "WHITE HANGING HEART T-LIGHT HOLDER", "84077": None}
    assert state["named"] is True


def test_write_rollup_partitions_by_key_so_empty_tasks_open_no_file(spark: SparkSession) -> None:
    table = "local.ceap.rollup_t_write_product"
    spark.sql(f"DROP TABLE IF EXISTS {table}")
    empty = spark.createDataFrame([], "product string, units long")
    write_rollup(spark, empty, table, "product")
    assert check_partitioned(spark, table)
    rows = spark.createDataFrame([("p1", 2), ("p2", 1)], "product string, units long")
    write_rollup(spark, rows.repartition(4), table, "product")
    write_rollup(spark, rows, table, "product")
    assert sorted(r["product"] for r in spark.table(table).collect()) == ["p1", "p2"]


def test_write_rollup_adds_the_key_partition_to_an_old_table(spark: SparkSession) -> None:
    table = "local.ceap.rollup_t_old_product"
    spark.sql(f"DROP TABLE IF EXISTS {table}")
    spark.sql(f"CREATE TABLE {table} (product string, units long) USING iceberg")
    assert not check_partitioned(spark, table)
    rows = spark.createDataFrame([("p1", 2)], "product string, units long")
    write_rollup(spark, rows, table, "product")
    assert check_partitioned(spark, table)
    assert [r["units"] for r in spark.table(table).collect()] == [2]


def test_check_plan_rejects_unsafe_names(shop: dict[str, Any]) -> None:
    with pytest.raises(ValueError):
        check_plan({**shop, "lines": {**shop["lines"], "item": "x`; drop"}})
    with pytest.raises(ValueError):
        check_plan({**shop, "empty": [{"dataset": "t_products", "version": 1, "columns": ["a`b"]}]})
    with pytest.raises(ValueError):
        check_plan({**shop, "empty": [{"dataset": "t_products", "version": "x", "columns": ["a"]}]})
    with pytest.raises(ValueError):
        check_plan({**shop, "table": "ds_orders"})
    with pytest.raises(ValueError):
        check_plan({**shop, "dataset": "Bad-Id"})


def test_build_state_counts_every_filter(shop: dict[str, Any]) -> None:
    from datetime import UTC, datetime

    counts = {
        "all": 9,
        "no_review": 1,
        "low_score": 2,
        "few_photos": 3,
        "incomplete": 4,
        "buyers": 5,
    }
    item = build_state(shop, counts, datetime(2026, 12, 14, tzinfo=UTC))
    body = json.loads(item["body"]["S"])
    assert body["rows"] == 9 and body["buyers"] == 5 and body["builtAt"] == "2026-12-14T00:00:00Z"
    assert set(body["versions"]) == {"t_items", "t_orders", "t_people", "t_products", "t_reviews"}


@settings(
    max_examples=15, deadline=None, suppress_health_check=[HealthCheck.function_scoped_fixture]
)
@given(
    hs.lists(
        hs.tuples(hs.integers(0, 20), hs.floats(0, 5), hs.integers(0, 3)), min_size=1, max_size=8
    )
)
def test_flags_never_mark_low_score_under_five_reviews(
    spark: SparkSession, rows: list[tuple[int, float, int]]
) -> None:
    df = spark.createDataFrame(
        [
            (f"p{i}", None, None, 1, 1, 1, 1.0, n, s * n, 0, photos, 1.0)
            for i, (n, s, photos) in enumerate(rows)
        ],
        "product string, category string, name string, units long, orders long, buyers long, "
        "revenue double, reviews long, score_sum double, no_review_buyers long, photos int, "
        "completeness double",
    )
    for r in add_flags(df, {"reviews": {"key": "o"}, "products": {"key": "p"}}).collect():
        assert "low_score" not in r["flags"] or r["reviews"] >= 5
        assert ("no_review" in r["flags"]) == (r["reviews"] == 0)
        assert ("few_photos" in r["flags"]) == (r["photos"] <= 1)
