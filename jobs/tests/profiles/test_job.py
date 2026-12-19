import json
from datetime import datetime, timedelta
from typing import Any

import pytest
from pyspark.sql import SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.cube.job import run as run_cube
from ceap_jobs.find.common import PROFILE_COLUMNS
from ceap_jobs.profiles.job import run
from ceap_jobs.profiles.plan import read_profile_plan


class Puts:
    def __init__(self) -> None:
        self.items: list[dict[str, Any]] = []

    def put_item(self, **kwargs: Any) -> None:
        self.items.append(kwargs["Item"])

    def body(self) -> dict[str, Any]:
        result: dict[str, Any] = json.loads(self.items[-1]["body"]["S"])
        return result


def args(dataset: str, plan: dict[str, Any], personal: bool = False) -> list[str]:
    out = ["--dataset_id", dataset, "--dataset_version", "1", "--run_id", "r1"]
    out += ["--state_table", "state", "--catalog", "local", "--personal_catalog", "localpersonal"]
    out += ["--code_version", "abc", "--personal_key", "true" if personal else "false"]
    return [*out, "--plan", json.dumps(plan)]


def profiles(spark: SparkSession, table: str) -> dict[tuple[str, str], float]:
    rows = spark.table(table).where("_dataset_version = 1").collect()
    return {(r["entity_key"], r["measure"]): r["value"] for r in rows}


def save(
    spark: SparkSession, rows: list[tuple[Any, ...]], cols: list[str] | str, name: str
) -> None:
    df = spark.createDataFrame(rows, cols).withColumn("_dataset_version", sf.lit(1))
    df.writeTo(f"local.ceap.ds_{name}").using("iceberg").createOrReplace()


@pytest.fixture(scope="module")
def zone_cube(spark: SparkSession) -> None:
    start = datetime(2015, 6, 1, 0, 0)
    rows = []
    for i in range(300):
        zone = "161" if i % 3 else "237"
        t = start + timedelta(days=i % 14, hours=18 if zone == "237" else 8 + i % 2)
        rows.append((t, t + timedelta(seconds=600), 2.0, 10.0, 1 + i % 2, zone))
    cols = ["pickup", "dropoff", "trip_distance", "fare_amount", "payment_type", "zone"]
    save(spark, rows, cols, "pz")
    plan = {
        "dataset": "pz",
        "version": 1,
        "rows": 300,
        "shape": "trip",
        "time": "pickup",
        "end": "dropoff",
        "place": "zone",
        "amount": "fare_amount",
        "distance": "trip_distance",
        "card": "payment_type",
        "cardValue": "1",
        "cashValue": "2",
        "measures": ["trip_distance", "fare_amount", "_duration", "_fpm"],
    }
    run_cube(
        ["--plan", json.dumps(plan), "--state_table", "t", "--catalog", "local"], Puts(), spark
    )


def test_zones_get_their_hourly_shape_speed_fare_and_card_share_from_the_cube(
    spark: SparkSession, zone_cube: None
) -> None:
    db = Puts()
    plan = {"kind": "zone", "distance": "trip_distance", "amount": "fare_amount"}
    written = run(args("pz", plan), db, spark)
    got = profiles(spark, "local.ceap.ds_pz__profiles")
    assert written == len(got)
    assert got[("161", "rows")] == 200 and got[("237", "rows")] == 100
    assert got[("161", "speed_mph")] == pytest.approx(12.0)
    assert got[("161", "fare_per_mile")] == pytest.approx(5.0)
    assert got[("237", "card_share")] == pytest.approx(0.5, abs=0.02)
    hours = {m: v for (k, m), v in got.items() if k == "237" and m.startswith("rides_")}
    assert set(hours) <= {"rides_weekday_h18", "rides_weekend_h18"}
    assert sum(hours.values()) == pytest.approx(2.0)
    assert {k for k, _ in got} == {"161", "237"}
    assert db.body()["state"] == "succeeded" and db.body()["finder"] == "profiles"
    cube = spark.table("local.ceap.ds_pz__cube")
    assert "entity_key" not in cube.columns and "measure" not in cube.columns


CARD_COLS = ["card", "timestamp", "amount", "mcc", "use_chip", "is_fraud"]


@pytest.fixture(scope="module")
def cards(spark: SparkSession) -> None:
    rows = []
    for i in range(240):
        card = 1000 + i % 4
        hour = 2 if card == 1003 else 14
        t = datetime(2019, 1, 1, hour) + timedelta(days=i)
        chip = "Chip Transaction" if card in (1000, 1001) else "Swipe Transaction"
        amount = -5.0 if i % 40 == 0 else 50.0 if card != 1002 else 500.0
        rows.append((card, t, amount, 5411 if i % 2 else 5045, chip, int(card == 1003)))
    save(spark, rows, CARD_COLS, "pcard")


CARD_PLAN = {
    "kind": "card",
    "key": "card",
    "time": "timestamp",
    "amount": "amount",
    "code": "mcc",
    "flag": "use_chip",
    "flagValue": "Chip Transaction",
    "flagName": "chip",
    "labels": ["is_fraud"],
}


def test_card_profiles_of_a_personal_key_go_only_to_the_personal_catalog(
    spark: SparkSession, cards: None
) -> None:
    run(args("pcard", CARD_PLAN, personal=True), Puts(), spark)
    assert not spark.catalog.tableExists("local.ceap.ds_pcard__profiles")
    assert not spark.catalog.tableExists("local.ceap.ds_pcard__cube")
    table = "localpersonal.ceap.ds_pcard__profiles"
    assert spark.table(table).columns == [n for n, _ in PROFILE_COLUMNS]
    got = profiles(spark, table)
    assert got[("1000", "rows")] == 60
    assert got[("1000", "chip_share")] == 1.0 and got[("1002", "chip_share")] == 0.0
    assert got[("1003", "night_share")] == 1.0 and got[("1000", "night_share")] == 0.0
    assert got[("1000", "code_5045")] == 1.0 and ("1000", "code_5411") not in got
    assert got[("1001", "code_5411")] == 1.0
    assert got[("1002", "amount_e2")] == 1.0
    assert got[("1000", "amount_e1")] + got[("1000", "amount_neg")] == pytest.approx(1.0)
    assert not any("fraud" in m for _, m in got)
    kinds = spark.table(table).select("entity_kind").distinct().collect()
    assert [r[0] for r in kinds] == ["card"]


@pytest.mark.parametrize("field", ["code", "amount", "flag", "measures"])
def test_a_plan_that_reads_a_label_column_is_refused(field: str) -> None:
    plan: dict[str, Any] = {**CARD_PLAN, field: ["is_fraud"] if field == "measures" else "is_fraud"}
    with pytest.raises(ValueError, match="label column 'is_fraud'"):
        read_profile_plan(plan)


@pytest.mark.parametrize(
    "plan",
    [
        {"kind": "person"},
        {"kind": "card"},
        {"kind": "card", "key": "card; DROP"},
        {
            "kind": "customer",
            "key": "id",
            "joins": [{"dataset": "../x", "key": "id", "measure": "n"}],
        },
        {
            "kind": "customer",
            "key": "id",
            "joins": [{"dataset": "s", "key": "id", "measure": "N!"}],
        },
        {
            "kind": "customer",
            "key": "id",
            "joins": [{"dataset": "s", "key": "id", "measure": "n", "per": "week"}],
        },
        {"kind": "card", "key": "card", "flagValue": "x'; --"},
        {"kind": "card", "key": "account_id", "noun": "person; DROP"},
    ],
)
def test_a_plan_refuses_unsafe_or_incomplete_fields(plan: dict[str, Any]) -> None:
    with pytest.raises(ValueError):
        read_profile_plan(plan)


def test_templates_get_their_hourly_shape_and_level_mix(spark: SparkSession) -> None:
    rows = [
        (1, "base", "t1", "INFO", 3, 30),
        (1, "base", "t1", "WARN", 3, 10),
        (1, "base", "t1", "INFO", 4, 40),
        (1, "base", "t2", "ERROR", 23, 5),
        (1, "month", "t2", "ERROR", 23, 99),
        (2, "base", "t3", "INFO", 1, 7),
    ]
    cols = ["_dataset_version", "grain", "band", "kind", "hour", "rows"]
    df = spark.createDataFrame(rows, cols).withColumn(
        "_dataset_version", sf.col("_dataset_version").cast("int")
    )
    df.writeTo("local.ceap.ds_plog__cube").using("iceberg").createOrReplace()
    run(args("plog", {"kind": "template"}), Puts(), spark)
    got = profiles(spark, "local.ceap.ds_plog__profiles")
    assert got[("t1", "rows")] == 80 and got[("t2", "rows")] == 5
    assert got[("t1", "lines_h03")] == pytest.approx(0.5)
    assert got[("t1", "level_warn")] == pytest.approx(0.125)
    assert got[("t2", "level_error")] == 1.0
    assert ("t3", "rows") not in got


def test_telco_customers_join_sessions_complaints_and_their_plan(spark: SparkSession) -> None:
    start = datetime(2024, 1, 1)
    subs = [("s1", "p1", start), ("s2", "p2", start + timedelta(days=28)), ("s3", "p1", start)]
    save(spark, subs, ["subscriber_id", "plan", "signup_date"], "tsub")
    save(spark, [("p1", 30), ("p2", 55)], ["plan", "monthly_fee"], "tplans")
    sessions = [("s1", start + timedelta(days=d)) for d in range(0, 56, 2)]
    sessions += [("s2", start + timedelta(days=55)), ("sX", start)]
    save(spark, sessions, ["subscriber_id", "start_time"], "tsess")
    save(
        spark,
        [("s2", start), ("s2", start), ("s3", start)],
        ["subscriber_id", "complaint_time"],
        "tcomp",
    )
    plan = {
        "kind": "customer",
        "key": "subscriber_id",
        "since": "signup_date",
        "labels": ["churned"],
        "lookups": [
            {"dataset": "tplans", "on": "plan", "column": "monthly_fee", "measure": "monthly_spend"}
        ],
        "joins": [
            {
                "dataset": "tsess",
                "key": "subscriber_id",
                "measure": "sessions_per_week",
                "per": "week",
                "time": "start_time",
            },
            {"dataset": "tcomp", "key": "subscriber_id", "measure": "complaints"},
        ],
    }
    run(args("tsub", plan, personal=True), Puts(), spark)
    got = profiles(spark, "localpersonal.ceap.ds_tsub__profiles")
    assert got[("s1", "monthly_spend")] == 30 and got[("s2", "monthly_spend")] == 55
    assert got[("s1", "sessions_per_week")] == pytest.approx(28 / (55 / 7))
    assert got[("s2", "complaints")] == 2 and ("s1", "complaints") not in got
    assert got[("s1", "tenure_days")] == pytest.approx(55) and got[
        ("s2", "tenure_days")
    ] == pytest.approx(27)
    assert not any(k == "sX" for k, _ in got)


def test_snapshot_customers_average_their_columns_and_count_services(spark: SparkSession) -> None:
    rows = [
        ("c1", 12, 70.5, "Yes", "No", True),
        ("c2", 1, 20.0, "No", "No internet service", False),
    ]
    save(
        spark,
        rows,
        ["customer_id", "tenure", "monthly_charges", "tech_support", "streaming_tv", "partner"],
        "pchurn",
    )
    plan = {
        "kind": "customer",
        "key": "customer_id",
        "measures": ["tenure", "monthly_charges"],
        "services": ["tech_support", "streaming_tv", "partner"],
        "labels": ["churn"],
    }
    run(args("pchurn", plan), Puts(), spark)
    got = profiles(spark, "local.ceap.ds_pchurn__profiles")
    assert got[("c1", "tenure")] == 12 and got[("c1", "monthly_charges")] == 70.5
    assert got[("c1", "service_count")] == 2 and got[("c2", "service_count")] == 0
    assert got[("c2", "rows")] == 1


def test_a_version_with_no_entity_records_a_skip_and_writes_nothing(spark: SparkSession) -> None:
    save(spark, [(None, 1.0)], "card bigint, amount double", "pnone")
    db = Puts()
    assert run(args("pnone", {"kind": "card", "key": "card", "amount": "amount"}), db, spark) == 0
    assert db.body()["state"] == "skipped" and db.body()["skip"].startswith("No profiles")
    assert not spark.catalog.tableExists("local.ceap.ds_pnone__profiles")


def test_a_transaction_plan_names_its_entity_by_the_noun_it_is_given() -> None:
    plan = read_profile_plan({"kind": "card", "key": "account_id", "noun": "account"})
    assert plan.noun == "account"
    assert read_profile_plan({"kind": "card", "key": "card"}).noun == "card"
