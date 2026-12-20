import json
from typing import Any

import pytest
from hypothesis import HealthCheck, given, settings
from hypothesis import strategies as hs
from pyspark.sql import SparkSession

from ceap_jobs.checks.job import (
    MASK,
    Previous,
    build_item,
    build_proposed,
    is_safe_rule,
    judge_fresh,
    read_findings,
    read_names,
    read_roles,
    run,
    run_checks,
)
from ceap_jobs.checks.plan import (
    ColumnFacts,
    Roles,
    find_code_columns,
    find_dominant_shapes,
    find_outlier_days,
    plan_checks,
)
from ceap_jobs.ingest.job import main as ingest_main
from ceap_jobs.profile import job as profile_job
from ceap_jobs.profile.job import run as profile_run
from tests.ingest.test_job import FIXTURES


class FakeDb:
    def __init__(self, items: dict[tuple[str, str], dict[str, Any]] | None = None) -> None:
        self.items = items or {}

    def get_item(self, **kwargs: Any) -> dict[str, Any]:
        key = (kwargs["Key"]["pk"]["S"], kwargs["Key"]["sk"]["S"])
        item = self.items.get(key)
        return {"Item": item} if item else {}

    def query(self, **kwargs: Any) -> dict[str, Any]:
        pk = kwargs["ExpressionAttributeValues"][":pk"]["S"]
        found = [v for (p, _), v in sorted(self.items.items()) if p == pk]
        return {"Items": found}

    def put_item(self, **kwargs: Any) -> None:
        item = kwargs["Item"]
        self.items[(item["pk"]["S"], item["sk"]["S"])] = item

    def delete_item(self, **kwargs: Any) -> None:
        self.items.pop((kwargs["Key"]["pk"]["S"], kwargs["Key"]["sk"]["S"]), None)

    def transact_write_items(self, **kwargs: Any) -> None:
        for t in kwargs["TransactItems"]:
            self.put_item(**t["Put"])


def schema_item(key: list[str], time: str, pii: list[str]) -> dict[str, Any]:
    return {
        "schema": {
            "M": {
                "entityKey": {"L": [{"S": k} for k in key]},
                "timeColumn": {"S": time},
                "piiColumns": {"L": [{"S": p} for p in pii]},
            }
        }
    }


RETAIL_ROLES = schema_item(["stock_code"], "invoice_date", ["customer_id"])


@pytest.fixture(scope="module")
def retail(spark: SparkSession) -> list[str]:
    base = ["--dataset_id", "retail_checks", "--catalog", "local"]
    source = ["--source_uri", str(FIXTURES / "online_retail.csv"), "--format", "csv"]
    for version in ("1", "2"):
        ingest_main([*base, "--dataset_version", version, *source])
        profile_run([*base, "--dataset_version", version], NoS3())
    return base


class NoS3:
    def put_object(self, **kwargs: Any) -> None:
        raise AssertionError("no summary uri was given")


def direct_counts(spark: SparkSession) -> dict[str, int]:
    rows = spark.table("local.ceap.ds_retail_checks").where("_dataset_version = 1").collect()
    return {
        "not_empty:description": sum(1 for r in rows if not (r["description"] or "").strip()),
        "not_empty:customer_id": sum(1 for r in rows if r["customer_id"] is None),
        "non_negative:quantity": sum(
            1 for r in rows if r["quantity"] is not None and r["quantity"] < 0
        ),
        "non_negative:price": sum(1 for r in rows if r["price"] is not None and r["price"] < 0),
    }


def test_run_writes_one_finding_per_check_with_direct_counts(
    spark: SparkSession, retail: list[str]
) -> None:
    db = FakeDb({("DATASET#retail_checks", "VERSION#000001"): RETAIL_ROLES})
    outcomes = run([*retail, "--dataset_version", "1", "--state_table", "t"], db, spark)
    by_id = {o.check.check_id: o for o in outcomes}
    for check_id, want in direct_counts(spark).items():
        assert by_id[check_id].failing == want, check_id
    item = db.items[("FINDING#retail_checks#000001", "not_empty:description")]
    assert item["failing"]["N"] == str(by_id["not_empty:description"].failing)
    assert item["rows"]["N"] == "3000"
    assert "previous" not in item
    assert 0.0 <= float(item["fillable"]["N"]) <= 1.0
    customer_item = db.items[("FINDING#retail_checks#000001", "not_empty:customer_id")]
    assert "fillable" not in customer_item
    assert {"fresh:invoice_date", "volume:invoice_date"} <= set(by_id)
    customer = json.loads(
        db.items[("FINDING#retail_checks#000001", "not_empty:customer_id")]["examples"]["S"]
    )
    assert customer and all(e["customer_id"] == MASK for e in customer)


def test_a_rerun_and_the_next_version_carry_the_previous_counts(
    spark: SparkSession, retail: list[str]
) -> None:
    db = FakeDb(
        {
            ("DATASET#retail_checks", "VERSION#000002"): RETAIL_ROLES,
            ("FINDING#retail_checks#000002", "not_empty:gone"): {
                "sk": {"S": "not_empty:gone"},
                "failing": {"N": "1"},
            },
            ("FINDING#retail_checks#000002", "anomaly:rows"): {
                "sk": {"S": "anomaly:rows"},
                "failing": {"N": "3"},
                "source": {"S": "learned"},
            },
            ("FINDING#retail_checks#000001", "not_empty:description"): {
                "sk": {"S": "not_empty:description"},
                "failing": {"N": "7"},
            },
            ("FINDING#retail_checks#000001", "fresh:invoice_date"): {
                "sk": {"S": "fresh:invoice_date"},
                "failing": {"N": "0"},
                "newest": {"S": "2099-01-01"},
            },
        }
    )
    run([*retail, "--dataset_version", "2", "--state_table", "t"], db, spark)
    first = dict(db.items)
    assert ("FINDING#retail_checks#000002", "not_empty:gone") not in db.items
    assert ("FINDING#retail_checks#000002", "anomaly:rows") in db.items
    assert (
        db.items[("FINDING#retail_checks#000002", "not_empty:description")]["previous"]["N"] == "7"
    )
    assert db.items[("FINDING#retail_checks#000002", "fresh:invoice_date")]["failing"]["N"] == "1"
    run([*retail, "--dataset_version", "2", "--state_table", "t"], db, spark)
    strip = {k: {f: v for f, v in item.items() if f != "checkedAt"} for k, item in first.items()}
    again = {k: {f: v for f, v in item.items() if f != "checkedAt"} for k, item in db.items.items()}
    assert strip == again


def test_pattern_flags_codes_outside_the_dominant_shapes(spark: SparkSession) -> None:
    codes = [(f"{10000 + n}", f"{n}") for n in range(120)] + [("POST", "x"), ("85123A", "y")]
    codes += [(f"{20000 + n}b", "z") for n in range(10)] + [("9-1", "w")]
    df = spark.createDataFrame(codes, "stock_code string, note string")
    facts = [
        ColumnFacts("stock_code", "string", 133, 5.0),
        ColumnFacts("note", "string", 133, 30.0),
    ]
    outcomes = run_checks(df, facts, Roles(), {})
    pattern = next(o for o in outcomes if o.check.check_id == "pattern:stock_code")
    assert pattern.failing == 2
    assert sorted(e["stock_code"] for e in pattern.examples) == ["9-1", "POST"]
    assert not any(o.check.check_id == "pattern:note" for o in outcomes)


def test_a_negative_total_counts_the_reversal_codes_apart(spark: SparkSession) -> None:
    rows = [(1, 10.0)] * 5 + [(3, -5.0)] * 3 + [(4, -2.0), (1, -1.0)]
    df = spark.createDataFrame(rows, "payment_type bigint, total_amount double")
    facts = [ColumnFacts("payment_type", "bigint", 3), ColumnFacts("total_amount", "double", 4)]
    outcomes = run_checks(df, facts, Roles(), {})
    total = next(o for o in outcomes if o.check.check_id == "non_negative:total_amount")
    assert (total.failing, total.reversed) == (5, 4)
    assert build_item("taxi", 1, total, None)["reversed"] == {"N": "4"}


def test_unique_key_counts_rows_that_share_a_key(spark: SparkSession) -> None:
    rows = [(f"o{n}",) for n in range(200)] + [("o1",)]
    df = spark.createDataFrame(rows, "order_id string")
    facts = [ColumnFacts("order_id", "string", 200, 3.0)]
    outcomes = run_checks(df, facts, Roles(entity_key=["order_id"]), {})
    unique = next(o for o in outcomes if o.check.kind == "unique_key")
    assert unique.failing == 2


def test_volume_flags_days_far_from_the_median(spark: SparkSession) -> None:
    days = [("2024-01-01", 10), ("2024-01-02", 11), ("2024-01-03", 9), ("2024-01-04", 100)]
    assert find_outlier_days(days) == ["2024-01-04"]
    steady = [(f"2024-02-{n:02d}", 1000 + 100 * (n % 2)) for n in range(1, 21)]
    assert find_outlier_days(steady) == []
    assert find_outlier_days([*steady, ("2024-03-01", 10)]) == ["2024-03-01"]
    assert find_outlier_days(days[:2]) == []
    checks = plan_checks([ColumnFacts("at", "date", 4, 0, [])], Roles(time_column="at"), 4, {})
    assert [c.kind for c in checks] == ["not_empty", "fresh"]


def test_judge_fresh_and_build_item() -> None:
    assert judge_fresh("2024-01-02", None) == 0
    assert judge_fresh("2024-01-02", Previous(0, "2024-01-01")) == 0
    assert judge_fresh("2024-01-01", Previous(0, "2024-01-01")) == 1
    assert judge_fresh(None, Previous(0, "2024-01-01")) == 0


def test_read_roles_and_findings_page() -> None:
    db = FakeDb({("DATASET#d", "VERSION#000003"): schema_item(["k"], "t", ["email"])})
    assert read_roles(db, "t", "d", 3) == Roles(["k"], "t", ["email"])
    assert read_roles(db, "t", "d", 4) == Roles()

    class Paged(FakeDb):
        def query(self, **kwargs: Any) -> dict[str, Any]:
            if "ExclusiveStartKey" in kwargs:
                return {"Items": [{"sk": {"S": "b"}, "failing": {"N": "2"}}]}
            return {
                "Items": [{"sk": {"S": "a"}, "failing": {"N": "1"}}],
                "LastEvaluatedKey": {"x": 1},
            }

    assert read_findings(Paged(), "t", "d", 1) == {"a": Previous(1, None), "b": Previous(2, None)}


emails = hs.lists(
    hs.tuples(
        hs.from_regex(r"[a-z]{1,6}@x\.org", fullmatch=True), hs.sampled_from(["", "ok", None])
    ),
    min_size=1,
    max_size=15,
)


@settings(
    max_examples=15, deadline=None, suppress_health_check=[HealthCheck.function_scoped_fixture]
)
@given(rows=emails)
def test_no_example_shows_a_personal_value(
    spark: SparkSession, rows: list[tuple[str, str | None]]
) -> None:
    df = spark.createDataFrame(rows, "email string, note string")
    facts = [ColumnFacts("email", "string", len(rows), 8.0), ColumnFacts("note", "string", 3, 2.0)]
    outcomes = run_checks(df, facts, Roles(entity_key=["email"], personal=["email"]), {})
    values = {e for e, _ in rows}
    for o in outcomes:
        for example in o.examples:
            assert not values & set(example.values())
    note = next(o for o in outcomes if o.check.check_id == "not_empty:note")
    assert note.failing == sum(1 for _, n in rows if not (n or "").strip())
    item = build_item("d", 1, note, None)
    assert not any(v in item["examples"]["S"] for v in values)


def check_item(check_id: str, kind: str, column: str, rule: str, status: str) -> dict[str, Any]:
    return {
        "pk": {"S": "CHECK#retail_checks"},
        "sk": {"S": check_id},
        "kind": {"S": kind},
        "column": {"S": column},
        "rule": {"S": rule},
        "status": {"S": status},
        "source": {"S": "proposed"},
    }


def test_run_counts_accepted_proposed_checks_and_skips_the_rest(
    spark: SparkSession, retail: list[str]
) -> None:
    items = {
        ("DATASET#retail_checks", "VERSION#000001"): RETAIL_ROLES,
        ("CHECK#retail_checks", "a"): check_item(
            "a", "expected", "quantity", "quantity < 0", "accepted"
        ),
        ("CHECK#retail_checks", "b"): check_item("b", "rule", "price", "price >= 0", "accepted"),
        ("CHECK#retail_checks", "c"): check_item("c", "rule", "price", "price > 100", "proposed"),
        ("CHECK#retail_checks", "d"): check_item(
            "d", "rule", "price", "price > (select 1)", "accepted"
        ),
    }
    db = FakeDb(items)
    outcomes = run([*retail, "--dataset_version", "1", "--state_table", "t"], db, spark)
    by_id = {o.check.check_id: o for o in outcomes}
    counts = direct_counts(spark)
    assert "a" not in by_id
    assert by_id["non_negative:quantity"].failing == counts["non_negative:quantity"]
    assert by_id["non_negative:quantity"].check.source == "proposed"
    assert by_id["non_negative:quantity:other"].failing == 0
    assert by_id["b"].failing == counts["non_negative:price"]
    assert "c" not in by_id and "d" not in by_id
    assert db.items[("FINDING#retail_checks#000001", "b")]["source"]["S"] == "proposed"
    assert db.items[("FINDING#retail_checks#000001", "non_negative:quantity")]["source"]["S"] == (
        "proposed"
    )


def test_an_expected_rule_splits_the_findings_it_explains(spark: SparkSession) -> None:
    rows = [(f"{500000 + n}", 2) for n in range(150)] + [("C1", -1), ("C2", -2), ("3", -4)]
    df = spark.createDataFrame(rows, "invoice string, quantity int")
    facts = [ColumnFacts("invoice", "string", 153, 6.0), ColumnFacts("quantity", "int", 4)]
    item = check_item("e", "expected", "quantity", "quantity < 0 AND invoice LIKE 'C%'", "x")
    expected = build_proposed(item, ["invoice", "quantity"])
    assert expected is not None and expected.names == ("invoice", "quantity")
    outcomes = run_checks(df, facts, Roles(), {}, [expected])
    by_id = {o.check.check_id: o for o in outcomes}
    assert "e" not in by_id
    assert by_id["non_negative:quantity"].failing == 2
    assert by_id["non_negative:quantity"].check.source == "proposed"
    assert by_id["non_negative:quantity:other"].failing == 1
    assert by_id["non_negative:quantity:other"].check.source == "built_in"
    assert by_id["pattern:invoice"].failing == 2
    assert by_id["pattern:invoice:other"].failing == 1


def test_read_names_ignores_quoted_text() -> None:
    assert read_names("invoice LIKE 'quantity%'", ["invoice", "quantity"]) == ("invoice",)


@pytest.mark.parametrize(
    "rule",
    [
        "price > (select max(price) from other)",
        "price > 1; insert into x values (1)",
        "price > 1 -- note",
        "exists (select 1 from other.t)",
        "price in (select price from t)",
    ],
)
def test_is_safe_rule_refuses_reads_and_writes(rule: str) -> None:
    assert not is_safe_rule(rule)


def test_is_safe_rule_ignores_words_inside_quotes() -> None:
    assert is_safe_rule("description <> 'select from here'")


def test_build_proposed_skips_unknown_columns_and_kinds() -> None:
    assert (
        build_proposed(check_item("x", "rule", "nope", "nope > 1", "accepted"), ["price"]) is None
    )
    assert (
        build_proposed(check_item("x", "bad", "price", "price > 1", "accepted"), ["price"]) is None
    )
    assert build_proposed({"sk": {"S": "x"}, "kind": {"S": "rule"}}, ["price"]) is None


def test_a_big_version_plans_on_the_sample_and_counts_every_row(
    spark: SparkSession, retail: list[str], monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setattr(profile_job, "EXACT_ROWS", 0)
    monkeypatch.setattr(profile_job, "EXACT_BYTES", 0)
    db = FakeDb({("DATASET#retail_checks", "VERSION#000001"): RETAIL_ROLES})
    argv = [*retail, "--dataset_version", "1", "--state_table", "t"]
    argv += ["--catalog_id", "123456789012:s3tablescatalog/ceap-dev-tables"]
    outcomes = run(argv, db, spark)
    by_id = {o.check.check_id: o for o in outcomes}
    for check_id, want in direct_counts(spark).items():
        assert by_id[check_id].failing == want, check_id
        assert by_id[check_id].rows == 3000
    pin = db.items[("FINDING#retail_checks#000001", "non_negative:quantity")]["pinSql"]["S"]
    assert pin == (
        'SELECT count_if("quantity" < 0) AS failing FROM "s3tablescatalog/ceap-dev-tables".'
        '"ceap"."ds_retail_checks" WHERE _dataset_version = 1'
    )


def test_pattern_skips_city_names_and_reads_letter_runs_as_one_shape(spark: SparkSession) -> None:
    codes = [(f"AB{n:03d}", "x") for n in range(110)] + [("ABCD123", "y")]
    facts = [ColumnFacts("merchant_city", "string", 160, 7.0)]
    assert find_code_columns(facts, Roles()) == []
    df = spark.createDataFrame(codes, "code string, note string")
    shapes = find_dominant_shapes(df, ["code"])
    assert shapes["code"] == ["A999"]
