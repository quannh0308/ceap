import argparse
import io
import json
from typing import Any

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.blocks.run import BlockError, Context
from ceap_jobs.deep import export

ORDERS = {
    "dataset": "shop_orders",
    "version": 3,
    "key": "order_ref",
    "person": "buyer",
    "ordered": "placed_at",
}


def column_compiled(**roles: Any) -> dict[str, Any]:
    brain = {
        "name": "late",
        "dataset": "fam",
        "label": {"kind": "column", "table": "parcels", "version": 2, "condition": "late = 1"},
        "entity": {"table": "parcels", "key": ["parcel_ref"], "time": "sent_at"},
        "leakage": ["arrived_at"],
        "numbers": None,
        "categories": None,
        "amounts": None,
        "distinct": None,
        "rule": {"kind": ""},
    }
    return {"purpose": "classify", "brain": brain | roles}


def event_compiled(outcome: dict[str, Any]) -> dict[str, Any]:
    return {
        "purpose": "classify",
        "plan": {"dataset": "fam", "orders": ORDERS, "outcomes": [outcome]},
    }


def test_a_column_label_reads_its_own_table_even_with_no_feature_roles() -> None:
    got = export.label_source("column", column_compiled(), "", "cat")
    assert (got["table"], got["version"], got["key"]) == ("parcels", 2, ["parcel_ref"])
    assert got["condition"] == "late = 1"
    assert "numbers" not in got["spec"]


@pytest.mark.parametrize(
    "outcome",
    [
        {"name": "repurchase", "horizonDays": 90},
        {"name": "low-score-risk"},
        {"name": "review-writer"},
        {
            "name": "bulk-buyers",
            "custom": {
                "table": "shop_orders",
                "version": 3,
                "key": "order_ref",
                "time": "placed_at",
                "condition": "total > 10",
                "horizonDays": 30,
            },
        },
    ],
)
def test_every_event_label_reads_its_orders_with_the_given_rule(outcome: dict[str, Any]) -> None:
    got = export.label_source("event", event_compiled(outcome), "", "cat")
    assert (got["table"], got["version"], got["key"]) == ("shop_orders", 3, ["order_ref"])
    assert got["condition"] == ""
    assert got["spec"]["rule"]["kind"] == "given"
    assert got["spec"]["rule"]["words"]


@pytest.mark.parametrize("kind", ["forecast", "segment", "rank"])
def test_a_purpose_with_no_export_is_refused_with_its_name(kind: str) -> None:
    with pytest.raises(BlockError, match=f"a {kind} recipe has no export yet"):
        export.label_source(kind, {"purpose": kind}, "", "cat")


def test_the_label_condition_columns_leave_quoted_values_out() -> None:
    got = export.condition_columns("status = 'late status' AND `days_over` > 2")
    assert got == {"status", "AND", "days_over"}


def test_features_from_leakage_label_and_empty_columns_are_left_out_with_their_rule() -> None:
    spec = {
        "numbers": ["weight", "churned", "arrived_at"],
        "categories": ["courier"],
        "amounts": ["fee"],
        "leakage": ["arrived_at"],
    }
    names = ["r_weight", "r_churned", "r_arrived_at", "c_courier", "h_sum_fee_7d", "t_hour"]
    kept, dropped = export.pick_features(names, spec, "churned = 1", {"c_courier"})
    assert kept == ["r_weight", "h_sum_fee_7d", "t_hour"]
    assert dropped == [
        {"feature": "r_churned", "column": "churned", "rule": "label"},
        {"feature": "r_arrived_at", "column": "arrived_at", "rule": "leakage"},
        {"feature": "c_courier", "column": "courier", "rule": "empty"},
    ]


def test_an_export_with_only_the_clock_left_is_refused_naming_why() -> None:
    spec = {"leakage": ["arrived_at", "status"], "entity": {"time": "sent_at"}}
    why = export.refusal(spec, "sent_at", ["t_hour", "t_weekday"], [])
    assert why.startswith("the export has no feature from the data, so no model trains")
    assert "the recipe names 0 feature columns" in why
    assert "the leakage columns arrived_at, status are never features" in why
    assert "only the clock of sent_at is left (t_hour, t_weekday)" in why


def test_an_export_whose_every_feature_was_dropped_names_each_one() -> None:
    dropped = [{"feature": "r_churned", "column": "churned", "rule": "label"}]
    why = export.refusal({"numbers": ["churned"]}, "t", [], dropped)
    assert "the recipe names 1 feature columns (churned)" in why
    assert "r_churned (column churned) is left out because the label condition reads it" in why
    assert "no feature is left" in why


def test_one_feature_from_the_data_is_enough() -> None:
    assert export.refusal({}, "t", ["t_hour", "r_weight"], []) == ""
    assert export.refusal({}, "t", ["h_n_7d"], []) == ""


def test_empty_features_are_the_null_and_one_valued_ones(spark: SparkSession) -> None:
    rows = spark.createDataFrame(
        [(1.0, None, 5.0), (2.0, None, 5.0)], "r_a double, r_b double, r_c double"
    )
    assert export.empty_features(rows, ["r_a", "r_b", "r_c"]) == {"r_b", "r_c"}
    assert export.empty_features(rows, []) == set()


class Store:
    def __init__(self, files: dict[str, Any]) -> None:
        self.files = {k: json.dumps(v).encode() for k, v in files.items()}
        self.puts: list[str] = []

    def get_object(self, **kw: Any) -> dict[str, Any]:
        return {"Body": io.BytesIO(self.files[kw["Key"]])}

    def put_object(self, **kw: Any) -> None:
        self.puts.append(kw["Key"])


def test_a_clock_only_recipe_fails_in_the_export_before_anything_is_written(
    spark: SparkSession, monkeypatch: pytest.MonkeyPatch
) -> None:
    table = "local.ceap.ds_fam__feat_late_export"
    rows = [(f"p{i}", float(i), i % 2, True, float(i % 24), float(i % 7), 1.0) for i in range(60)]
    spark.createDataFrame(
        rows,
        "entity_key string, label_time double, label int, in_population boolean, "
        "t_hour double, t_weekday double, r_late double",
    ).writeTo(table).using("iceberg").createOrReplace()
    store = Store(
        {
            "d": {"data": {"compiled": column_compiled(numbers=["late"])}},
            "t": {"data": {"examples": {"table": table}, "cuts": [20.0, 40.0]}},
        }
    )
    args = argparse.Namespace(catalog="local")
    ctx = Context(
        {"recipeId": "r", "runId": "run1", "family": "fam"},
        "train",
        {"data": "d", "target": "t"},
        "b",
        store,
        None,
        args,
        spark=spark,
    )
    monkeypatch.setattr("sys.argv", ["job"])
    with pytest.raises(BlockError) as e:
        export.run_export(ctx)
    assert "r_late (column late) is left out because the label condition reads it" in str(e.value)
    assert "only the clock of sent_at is left (t_hour, t_weekday)" in str(e.value)
    assert store.puts == []


def test_rows_that_repeat_a_row_id_collapse_to_one_and_the_same_one(spark: SparkSession) -> None:
    rows = spark.createDataFrame(
        [("a", "train", 1.0), ("a", "train", 2.0), ("a", "train", 2.0), ("b", "test", 3.0)],
        "row_id string, window string, r_x double",
    )
    once = export.one_row_per_id(rows)
    assert export.repeated_ids(rows) == 1
    assert export.repeated_ids(once) == 0
    assert sorted(r["row_id"] for r in once.collect()) == ["a", "b"]
    flipped = spark.createDataFrame(list(reversed(rows.collect())), rows.schema)
    assert sorted(once.collect()) == sorted(export.one_row_per_id(flipped).collect())


def test_a_baseline_may_not_rate_a_label_or_leakage_column_unless_the_rule_names_it() -> None:
    columns = ["k_k_symbol", "k_type", "k_arrived_at", "k_flag", "r_amount"]
    spec = {"leakage": ["arrived_at"], "rule": {"kind": "flag", "columns": ["flag"]}}
    got = export.blocked_baseline(columns, spec, "k_symbol = 'SIPO' OR flag = 1")
    assert got == ["k_k_symbol", "k_arrived_at"]
