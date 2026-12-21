import json
from datetime import UTC, datetime
from typing import Any

import pandas as pd
from pyspark.sql import SparkSession

from ceap_jobs.find.anomaly import job
from ceap_jobs.find.common import finder_table
from tests.find import fixtures

COMMON = ["--dataset_version", "3", "--run_id", "r1", "--state_table", "state"]
COMMON += ["--catalog", "local", "--personal_catalog", "localpersonal", "--code_version", "abc"]


class Puts:
    def __init__(self) -> None:
        self.items: list[dict[str, Any]] = []

    def put_item(self, **kwargs: Any) -> None:
        self.items.append(kwargs)


def body(puts: Puts) -> dict[str, Any]:
    [item] = puts.items
    out: dict[str, Any] = json.loads(item["Item"]["body"]["S"])
    return out


def load_cards(spark: SparkSession, catalog: str, dataset: str) -> None:
    fixtures.load_table(spark, f"{catalog}.ceap.ds_{dataset}__profiles", "profiles")
    labels = pd.read_parquet(fixtures.DIR / "profile_labels.parquet")
    source = pd.DataFrame(
        {
            "_dataset_version": fixtures.VERSION,
            "card": labels["entity_key"],
            "fraud": labels["label"].astype(int),
        }
    )
    spark.createDataFrame(source).writeTo(f"local.ceap.ds_{dataset}").using(
        "iceberg"
    ).createOrReplace()


def test_taxi_days_are_flagged_and_judged(spark: SparkSession) -> None:
    fixtures.load_cube(spark, "local.ceap.ds_fxa__cube", "cube_place_hour_day")
    puts = Puts()
    written = job.run(["--dataset_id", "fxa", *COMMON], puts, spark)
    rows = spark.table(finder_table("local", "fxa", "anomalies")).toPandas()
    assert written == len(rows)
    summary = rows[rows["row_kind"] == "time_summary"].iloc[0]
    assert (summary["eligible"], summary["sparse"], summary["series"]) == (144, 0, "place_hour_day")
    times = rows[rows["row_kind"] == "time"]
    assert times.groupby(times["at"].dt.strftime("%Y-%m")).size().max() <= 20
    top = times.loc[times["score"].abs().idxmax()]
    assert top["series"] == "237 at 18"
    assert top["at"].to_pydatetime() == datetime(2015, 10, 14, 18)
    assert top["entity_kind"] == "place"
    assert bool(rows["judge_passed"].iloc[0])
    assert rows["judge_value"].iloc[0] >= 0.8
    record = body(puts)
    assert record["judge"]["name"] == "spike_recall"
    assert record["state"] == "succeeded"


def test_personal_cards_keep_their_keys_in_the_personal_catalog(spark: SparkSession) -> None:
    fixtures.load_cube(spark, "local.ceap.ds_fxc__cube", "cube_day")
    load_cards(spark, "localpersonal", "fxc")
    argv = ["--dataset_id", "fxc", "--personal_key", "true", *COMMON]
    argv += ["--entity_column", "card", "--label_column", "fraud"]
    job.run(argv, Puts(), spark)
    shared = spark.table(finder_table("local", "fxc", "anomalies")).toPandas()
    personal = spark.table(finder_table("localpersonal", "fxc", "anomalies")).toPandas()
    assert shared["entity_key"].isna().all()
    summary = shared[shared["row_kind"] == "entity_summary"].iloc[0]
    assert (summary["flagged"], summary["eligible"]) == (1, fixtures.CARDS)
    assert summary["label_share"] == 1.0
    assert summary["overall_share"] == 2 / fixtures.CARDS
    flagged = personal[personal["row_kind"] == "entity"]
    assert list(flagged["entity_key"]) == [fixtures.OUTLIERS[0]]
    assert shared["judge_name"].iloc[0] == "spike_recall"


def test_profiles_alone_are_judged_by_the_label_ratio(spark: SparkSession) -> None:
    load_cards(spark, "local", "fxe")
    argv = ["--dataset_id", "fxe", *COMMON, "--entity_column", "card", "--label_column", "fraud"]
    puts = Puts()
    job.run(argv, puts, spark)
    assert body(puts)["judge"] == {
        "name": "label_ratio",
        "value": fixtures.CARDS / 2,
        "bar": 1.0,
        "passed": True,
    }


def test_a_named_label_value_marks_the_labelled_entities(spark: SparkSession) -> None:
    load_cards(spark, "local", "fxy")
    yes = spark.table("local.ceap.ds_fxy").selectExpr(
        "_dataset_version", "card", "IF(fraud > 0, 'Yes', 'No') AS fraud"
    )
    yes.writeTo("local.ceap.ds_fxy").using("iceberg").createOrReplace()
    argv = ["--dataset_id", "fxy", *COMMON, "--entity_column", "card", "--label_column", "fraud"]
    puts = Puts()
    job.run([*argv, "--label_value", "Yes"], puts, spark)
    assert body(puts)["judge"]["value"] == fixtures.CARDS / 2


def test_the_pick_turns_off_the_entity_half(spark: SparkSession) -> None:
    load_cards(spark, "local", "fxq")
    argv = [
        "--dataset_id",
        "fxq",
        *COMMON,
        "--pick",
        '{"timeAnomaly": false, "entityAnomaly": false}',
    ]
    puts = Puts()
    assert job.run(argv, puts, spark) == 0
    assert body(puts)["state"] == "skipped"


def test_no_time_and_no_profiles_is_recorded_as_skipped(spark: SparkSession) -> None:
    puts = Puts()
    assert job.run(["--dataset_id", "fxn", *COMMON], puts, spark) == 0
    record = body(puts)
    assert record["state"] == "skipped"
    assert record["skip"] == job.NOTHING


def test_index_time_days_count_from_the_epoch() -> None:
    assert job.to_time("3", 5) == datetime(1970, 1, 4, 5, tzinfo=UTC)
    assert job.month_of("2015-06-01") == "2015-06"


def test_readings_score_each_elements_daily_mean_not_its_row_count(spark: SparkSession) -> None:
    rows = [
        ("2023-01-01", -1, "TMAX", 3, {"data_value": 300.0}, {"data_value": 3}),
        ("2023-01-01", -1, "PRCP", 1, {"data_value": 40.0}, {"data_value": 1}),
        ("2023-01-02", -1, "TMAX", 2, {"data_value": 220.0}, {"data_value": 2}),
    ]
    schema = "day string, hour int, kind string, rows long"
    schema += ", sums map<string,double>, counts map<string,long>"
    points = job.grain_points(spark.createDataFrame(rows, schema), "kind", True).collect()
    got = {(r["entity"], r["day"]): (r["value"], r["weight"]) for r in points}
    assert got[("TMAX", "2023-01-01")] == (100.0, 3.0)
    assert got[("TMAX", "2023-01-02")] == (110.0, 2.0)
    assert got[("PRCP", "2023-01-01")] == (40.0, 1.0)
