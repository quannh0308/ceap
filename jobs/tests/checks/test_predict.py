from pyspark.sql import SparkSession

from ceap_jobs.checks.plan import ColumnFacts, Roles, build_not_empty
from ceap_jobs.checks.predict import can_predict, measure_fillable

ROLES = Roles(["code"], None, ["email"])


def build_rows(groups: int, per_group: int, odd_every: int) -> list[tuple[str, str | None]]:
    rows: list[tuple[str, str | None]] = []
    for g in range(groups):
        for n in range(per_group):
            value = f"other {n}" if odd_every and n % odd_every == 0 else f"Item  {g}"
            rows.append((f"c{g}", value))
        rows.append((f"c{g}", None))
    return rows


def test_a_value_shared_by_its_key_is_fully_predictable(spark: SparkSession) -> None:
    df = spark.createDataFrame(build_rows(200, 10, 0), "code string, description string")
    check = build_not_empty(ColumnFacts("description", "string"))
    assert measure_fillable(df, check, ROLES) == 1.0


def test_unique_values_per_row_are_not_predictable(spark: SparkSession) -> None:
    rows = [(f"c{n}", f"text {n}") for n in range(2000)] + [("c1", None)]
    df = spark.createDataFrame(rows, "code string, description string")
    check = build_not_empty(ColumnFacts("description", "string"))
    assert measure_fillable(df, check, ROLES) == 0.0


def test_a_mixed_column_scores_between_zero_and_one(spark: SparkSession) -> None:
    df = spark.createDataFrame(build_rows(300, 10, 2), "code string, description string")
    check = build_not_empty(ColumnFacts("description", "string"))
    share = measure_fillable(df, check, ROLES)
    assert share is not None and 0.3 < share < 0.7
    assert measure_fillable(df, check, ROLES) == share


def test_only_empty_value_checks_on_plain_columns_are_measured() -> None:
    desc = build_not_empty(ColumnFacts("description", "string"))
    assert can_predict(desc, ROLES)
    assert not can_predict(build_not_empty(ColumnFacts("email", "string")), ROLES)
    assert not can_predict(build_not_empty(ColumnFacts("code", "string")), ROLES)
    assert not can_predict(desc, Roles([], None, []))
    assert not can_predict(desc, Roles(["a", "b"], None, []))


def test_an_empty_sample_gives_no_estimate(spark: SparkSession) -> None:
    df = spark.createDataFrame([("c1", None)], "code string, description string")
    check = build_not_empty(ColumnFacts("description", "string"))
    assert measure_fillable(df, check, ROLES) is None
    assert measure_fillable(df, build_not_empty(ColumnFacts("email", "string")), ROLES) is None
