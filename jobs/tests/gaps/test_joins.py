import argparse
from datetime import date
from typing import Any

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.features.job import FeatureError, FeatureProgram, render_feature_joins
from ceap_jobs.gaps.job import (
    GapError,
    StoredProgram,
    check_relations,
    render_with_joins,
    snapshot_joins,
)
from ceap_jobs.gaps.joins import (
    JoinRead,
    Relation,
    UnknownJoinError,
    build_relation_item,
    count_orphans,
    find_relations,
    parse_joins,
    pick_join_key,
    render_joins,
    snapshot_view,
    write_relations,
)


class FakeTable:
    def __init__(self, keys: dict[str, list[str]]) -> None:
        self.keys = keys
        self.put: list[dict[str, Any]] = []

    def get_item(self, **kwargs: Any) -> Any:
        dataset = kwargs["Key"]["pk"]["S"].removeprefix("DATASET#")
        if dataset not in self.keys:
            return {}
        key = {"L": [{"S": c} for c in self.keys[dataset]]}
        return {"Item": {"schema": {"M": {"entityKey": key}}}}

    def put_item(self, **kwargs: Any) -> Any:
        self.put.append(kwargs["Item"])
        return {}


def test_parse_joins_reads_the_run_input() -> None:
    got = parse_joins('[{"name": "customers", "dataset": "m31_customers", "version": 2}]')
    assert got == [JoinRead("customers", "m31_customers", 2)]
    assert parse_joins("") == []
    with pytest.raises(ValueError, match="join name"):
        parse_joins('[{"name": "Bad", "dataset": "x", "version": 1}]')


def test_render_joins_replaces_known_names_and_rejects_others() -> None:
    sql = "SELECT * FROM a JOIN {{dataset:customers}} c JOIN {{dataset:customers}} d"
    assert render_joins(sql, {"customers": "v"}) == "SELECT * FROM a JOIN v c JOIN v d"
    with pytest.raises(UnknownJoinError, match="reviews"):
        render_joins("SELECT * FROM {{dataset:reviews}}", {})
    with pytest.raises(GapError, match="unknown_join"):
        render_with_joins("SELECT * FROM {{dataset:reviews}}", {})


@pytest.mark.parametrize(
    ("base_key", "base_cols", "joined_key", "joined_cols", "want"),
    [
        (
            ["order_id"],
            ["order_id", "customer_id"],
            ["customer_id"],
            ["customer_id"],
            ["customer_id"],
        ),
        (["order_id"], ["order_id"], ["review_id"], ["review_id", "order_id"], []),
        (["order_id"], ["order_id"], ["order_id"], ["order_id"], []),
        (["order_id"], ["order_id"], ["review_id"], ["review_id"], []),
        ([], ["a"], [], ["a"], []),
    ],
)
def test_pick_join_key(
    base_key: list[str],
    base_cols: list[str],
    joined_key: list[str],
    joined_cols: list[str],
    want: list[str],
) -> None:
    assert pick_join_key(base_key, base_cols, joined_key, joined_cols) == want


def orders(spark: SparkSession) -> Any:
    rows = [("o1", "c1"), ("o2", "c2"), ("o3", "c9"), ("o4", None)]
    return spark.createDataFrame(rows, "order_id string, customer_id string")


def test_count_orphans_counts_base_rows_without_a_match(spark: SparkSession) -> None:
    customers = spark.createDataFrame([("c1",), ("c2",), ("c2",)], "customer_id string")
    assert count_orphans(orders(spark), customers, ["customer_id"]) == (1, 4)


def test_find_and_write_relations(spark: SparkSession) -> None:
    orders(spark).createOrReplaceTempView("snapshot_ds_m31_orders")
    spark.createDataFrame([("c1",)], "customer_id string").createOrReplaceTempView(
        "snapshot_join_customers"
    )
    spark.createDataFrame([("r1",)], "review_id string").createOrReplaceTempView(
        "snapshot_join_notes"
    )
    db = FakeTable(
        {"m31_orders": ["order_id"], "m31_customers": ["customer_id"], "m31_notes": ["review_id"]}
    )
    base = JoinRead("dataset", "m31_orders", 3)
    joins = [JoinRead("customers", "m31_customers", 1), JoinRead("notes", "m31_notes", 1)]
    relations = find_relations(spark, db, "t", base, joins)
    assert relations == [Relation(joins[0], ["customer_id"], 2, 4)]
    write_relations(db, "t", base, relations)
    item = db.put[0]
    assert item["pk"]["S"] == "FINDING#m31_orders#000003"
    assert item["sk"]["S"] == "relation:customers"
    assert item["kind"]["S"] == "relation" and item["joined"]["S"] == "m31_customers"
    assert (item["failing"]["N"], item["rows"]["N"], item["share"]["N"]) == ("2", "4", "0.500000")


def test_build_relation_item_with_no_rows() -> None:
    r = Relation(JoinRead("c", "d", 1), ["k"], 0, 0)
    assert build_relation_item("b", 1, r)["share"]["N"] == "0.000000"


def test_snapshot_joins_reads_each_version(spark: SparkSession) -> None:
    rows = [
        ("c1", 1, date(2026, 12, 1)),
        ("c2", 2, date(2026, 12, 1)),
        ("c3", 1, date(2026, 12, 20)),
    ]
    df = spark.createDataFrame(rows, "customer_id string, _dataset_version int, _ingest_day date")
    df.createOrReplaceTempView("m31_people_source")
    view = snapshot_view(spark, "m31_people_source", JoinRead("people", "x", 1), date(2026, 12, 9))
    assert [r.customer_id for r in spark.table(view).collect()] == ["c1"]
    assert snapshot_joins(spark, "local", [], date(2026, 12, 9)) == {}


def test_check_relations_skips_programs_without_joins(spark: SparkSession) -> None:
    db = FakeTable({})
    args = argparse.Namespace(joins=[], state_table="t", dataset_version=1)
    check_relations(spark, db, args, StoredProgram("x", [], 0, "SELECT 1"))
    assert db.put == []


def test_render_feature_joins(spark: SparkSession) -> None:
    p = FeatureProgram(
        "combo", "orders", "", joins={"people": "people_t"}, catalog="local", namespace="ceap"
    )
    spark.sql("CREATE NAMESPACE IF NOT EXISTS local.ceap")
    spark.createDataFrame([("c1",)], "customer_id string").writeTo(
        "local.ceap.ds_people_t"
    ).createOrReplace()
    sql = render_feature_joins(spark, p, "SELECT * FROM {{dataset:people}}")
    assert sql == "SELECT * FROM features_join_people"
    with pytest.raises(FeatureError, match="unknown_join"):
        render_feature_joins(spark, p, "SELECT * FROM {{dataset:other}}")
