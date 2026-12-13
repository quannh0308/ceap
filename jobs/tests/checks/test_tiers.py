from pyspark.sql import SparkSession

from ceap_jobs.checks.job import build_tier_item
from ceap_jobs.checks.plan import ColumnFacts, Roles
from ceap_jobs.checks.tiers import TIERS, find_value_tiers, is_person_key, pick_amount

FACTS = [
    ColumnFacts("customer_id", "string"),
    ColumnFacts("step", "bigint"),
    ColumnFacts("amount", "double"),
    ColumnFacts("quantity", "int"),
]
ROLES = Roles(["customer_id"], "step", [])


def build_rows() -> list[tuple[str, int, float, int]]:
    rows = [("big", 1, 5000.0, 1), ("big", 99, 5000.0, 1)]
    rows += [("quiet", 1, 10.0, 1), ("quiet", 10, 10.0, 1)]
    rows += [("drop", 5, 19.0, 1), ("drop", 90, -1.0, 1)]
    rows += [("fresh", 95, 10.0, 1)]
    rows += [("grow", 20, 10.0, 1), ("grow", 80, 20.0, 1)]
    rows += [(f"c{n}", 30 + n % 15, 20.0, 1) for n in range(40)]
    rows += [(f"c{n}", 85, 25.0, 1) for n in range(40)]
    return rows


def test_tiers_follow_the_spend_rules(spark: SparkSession) -> None:
    df = spark.createDataFrame(
        build_rows(), "customer_id string, step bigint, amount double, quantity int"
    )
    tiers = find_value_tiers(df, FACTS, ROLES)
    assert tiers is not None
    assert tiers.amount == "amount"
    assert tiers.customers == 45
    assert set(tiers.counts) == set(TIERS)
    assert tiers.counts["top"] == 1
    assert tiers.counts["dormant"] == 1
    assert tiers.counts["at_risk"] == 1
    assert tiers.counts["new"] == 1
    assert tiers.counts["growing"] == 41
    assert sum(tiers.counts.values()) == tiers.customers


def test_tiers_need_a_person_key_a_time_and_an_amount(spark: SparkSession) -> None:
    df = spark.createDataFrame(
        build_rows(), "customer_id string, step bigint, amount double, quantity int"
    )
    assert find_value_tiers(df, FACTS, Roles(["stock_code"], "step", [])) is None
    assert find_value_tiers(df, FACTS, Roles(["customer_id"], None, [])) is None
    assert find_value_tiers(df, FACTS[:2], ROLES) is None


def test_amount_and_key_choice() -> None:
    assert (
        pick_amount([ColumnFacts("quantity", "int"), ColumnFacts("unit_price", "double")])
        == "unit_price"
    )
    assert pick_amount([ColumnFacts("quantity", "int")]) is None
    assert is_person_key(Roles(["name_orig"], "step", ["name_orig"]))
    assert is_person_key(Roles(["account_id"], None, []))
    assert not is_person_key(Roles(["stock_code"], None, []))
    assert not is_person_key(Roles(["a", "b"], None, ["a"]))


def test_tier_item_is_not_a_failing_finding(spark: SparkSession) -> None:
    df = spark.createDataFrame(
        build_rows(), "customer_id string, step bigint, amount double, quantity int"
    )
    tiers = find_value_tiers(df, FACTS, ROLES)
    assert tiers is not None
    item = build_tier_item("pay", 2, tiers)
    assert item["pk"]["S"] == "FINDING#pay#000002"
    assert item["sk"]["S"] == "value_tier:amount"
    assert item["failing"]["N"] == "0"
    assert item["tiers"]["M"]["top"]["N"] == "1"
