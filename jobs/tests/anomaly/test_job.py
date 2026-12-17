import json
from typing import Any

import pandas as pd
import pytest
from hypothesis import HealthCheck, assume, given, settings
from hypothesis import strategies as hs
from pyspark.sql import SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.anomaly.job import CHECK_ID, NOTHING_TO_LEARN, build_item, run, scan
from ceap_jobs.anomaly.model import (
    MASK,
    Features,
    Roles,
    build_example,
    choose_features,
    explain_code,
    explain_row,
    fit_forest,
    format_number,
    score_frame,
)
from ceap_jobs.ingest.job import main as ingest_main
from tests.checks.test_job import RETAIL_ROLES, FakeDb, schema_item
from tests.ingest.test_job import FIXTURES

PK = "FINDING#retail_anomaly#000001"


@pytest.fixture(scope="module")
def retail(spark: SparkSession) -> list[str]:
    base = ["--dataset_id", "retail_anomaly", "--catalog", "local"]
    source = ["--source_uri", str(FIXTURES / "online_retail.csv"), "--format", "csv"]
    ingest_main([*base, "--dataset_version", "1", *source])
    return [*base, "--state_table", "t"]


def test_run_writes_one_learned_finding_without_personal_values(
    spark: SparkSession, retail: list[str]
) -> None:
    db = FakeDb({("DATASET#retail_anomaly", "VERSION#000001"): RETAIL_ROLES})
    outcome = run([*retail, "--dataset_version", "1"], db, spark)
    item = db.items[(PK, CHECK_ID)]
    assert item["source"]["S"] == "learned" and item["kind"]["S"] == "anomaly"
    assert item["rows"]["N"] == "3000"
    assert 1 <= outcome.failing <= 10
    examples = json.loads(item["examples"]["S"])
    assert 1 <= len(examples) <= 5
    assert len({json.dumps(e, sort_keys=True) for e in examples}) == len(examples)
    assert all(e["why"] and e.get("customer_id", MASK) == MASK for e in examples)
    customers = {
        str(r["customer_id"]) for r in spark.table("local.ceap.ds_retail_anomaly").collect()
    }
    assert not any(v in customers for e in examples for v in e.values() if v != "")
    again = run([*retail, "--dataset_version", "1"], db, spark)
    assert again.failing == outcome.failing and again.examples == outcome.examples


def test_a_version_above_the_row_cap_reads_its_thinned_sample(
    spark: SparkSession, retail: list[str]
) -> None:
    db = FakeDb({("DATASET#retail_anomaly", "VERSION#000002"): RETAIL_ROLES})
    db.items[(PK, CHECK_ID)] = {"failing": {"N": "4"}}
    spark.sql("SELECT 1").collect()
    ingest_main(
        [
            "--dataset_id",
            "retail_anomaly",
            "--catalog",
            "local",
            "--dataset_version",
            "2",
            "--source_uri",
            str(FIXTURES / "online_retail.csv"),
            "--format",
            "csv",
        ]
    )
    outcome = run([*retail, "--dataset_version", "2", "--row_cap", "100"], db, spark)
    item = db.items[("FINDING#retail_anomaly#000002", CHECK_ID)]
    assert "read a sample of" in item["note"]["S"]
    assert 50 <= outcome.rows <= 150
    assert item["previous"]["N"] == "4"


def test_a_table_with_no_sample_skips_a_version_above_the_row_cap(spark: SparkSession) -> None:
    rows = [(str(i), float(i)) for i in range(300)]
    df = spark.createDataFrame(rows, "code string, amount double")
    df = df.withColumn("_dataset_version", sf.lit(1)).withColumn("_ingest_day", sf.current_date())
    df.writeTo("local.ceap.ds_nosample").using("iceberg").create()
    db = FakeDb()
    base = ["--dataset_id", "nosample", "--catalog", "local", "--state_table", "t"]
    run([*base, "--dataset_version", "1", "--row_cap", "100"], db, spark)
    item = db.items[("FINDING#nosample#000001", CHECK_ID)]
    assert "300 rows" in item["note"]["S"] and item["failing"]["N"] == "0"


def test_scan_without_features_says_so(spark: SparkSession) -> None:
    df = spark.createDataFrame([("a@x.org",), ("b@x.org",)], "email string")
    outcome = scan(spark, df, Roles(personal=["email"]), 10)
    assert outcome.note == NOTHING_TO_LEARN
    assert "note" in build_item("d", 1, outcome, None)


def test_choose_features_keeps_numbers_and_codes() -> None:
    dtypes = [
        ("id", "string"),
        ("qty", "int"),
        ("price", "decimal(10,2)"),
        ("country", "string"),
        ("note", "string"),
        ("email", "string"),
        ("at", "timestamp"),
        ("_dataset_version", "int"),
    ]
    distinct = {"id": 100, "country": 5, "note": 90, "email": 8}
    roles = Roles(["id"], "at", ["email"])
    assert choose_features(dtypes, distinct, 100, roles) == Features(["qty", "price"], ["country"])


def test_explanations_read_in_plain_words() -> None:
    sample = pd.DataFrame({"quantity": [float(n % 24 + 1) for n in range(200)], "code": 0.5})
    fitted = fit_forest(sample, Features(["quantity"], ["code"]), 1)
    row = {"quantity": 80995, "code": "POST", "_f_code": 0.0001}
    why = explain_row(row, fitted, 10_000)
    assert why.startswith("quantity 80,995 is far above the usual 2 to 23")
    assert "code 'POST' is rare: 1 of 10,000 rows" in why
    assert explain_row({"quantity": 5, "_f_code": 0.5}, fitted, 10) == (
        "the mix of its values is unlike the other rows"
    )
    assert "far below" in explain_row({"quantity": -9}, fitted, 10)
    assert explain_code("c", "x", 0.5, 10) is None
    assert format_number(1.5) == "1.50"


frames = hs.lists(
    hs.tuples(hs.floats(-1e6, 1e6), hs.floats(0, 1), hs.one_of(hs.none(), hs.floats(-5, 5))),
    min_size=5,
    max_size=60,
)


@settings(max_examples=20, deadline=None)
@given(rows=frames, seed=hs.integers(0, 1000))
def test_scoring_is_deterministic_for_a_fixed_seed(
    rows: list[tuple[float, float, float | None]], seed: int
) -> None:
    sample = pd.DataFrame(rows, columns=["a", "b", "c"])
    features = Features(["a", "c"], ["b"])
    first = score_frame(fit_forest(sample, features, seed), sample)
    second = score_frame(fit_forest(sample.copy(), features, seed), sample)
    assert first.tolist() == second.tolist()


names = hs.sampled_from(["id", "email", "qty", "city", "phone", "price"])


@settings(max_examples=50, deadline=None, suppress_health_check=[HealthCheck.too_slow])
@given(
    personal=hs.lists(names, unique=True),
    key=hs.lists(names, max_size=1),
    values=hs.lists(hs.text(min_size=3, max_size=8), min_size=6, max_size=6),
)
def test_no_personal_column_is_a_feature_or_shown(
    personal: list[str], key: list[str], values: list[str]
) -> None:
    columns = ["id", "email", "qty", "city", "phone", "price"]
    kinds = ["string", "string", "int", "string", "string", "double"]
    roles = Roles(key, None, personal)
    dtypes = list(zip(columns, kinds, strict=True))
    features = choose_features(dtypes, dict.fromkeys(columns, 3), 50, roles)
    assert not set(features.names) & set(personal)
    assume(features.names != [])
    sample = pd.DataFrame({f: [float(n) for n in range(20)] for f in features.names})
    fitted = fit_forest(sample, features, 3)
    row: dict[str, Any] = dict(zip(columns, values, strict=True))
    row.update({n: 1.0 for n in features.numeric} | {f"_f_{c}": 0.5 for c in features.codes})
    shown = build_example(row, fitted, roles, 50)
    for p in personal:
        assert shown.get(p, MASK) == MASK
    assert set(shown) <= {*columns, "why"}


def test_schema_item_roles_feed_the_scan() -> None:
    assert schema_item(["k"], "t", ["p"])["schema"]["M"]["piiColumns"]["L"] == [{"S": "p"}]
