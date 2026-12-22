import json
from typing import Any

import pytest
from pyspark.sql import SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.find.changes import job
from ceap_jobs.find.changes.split import COUNT_TOLERANCE
from ceap_jobs.find.common import finder_table
from tests.find import fixtures

ARGS = ["--dataset_version", str(fixtures.VERSION), "--run_id", "r1"]
ARGS += ["--state_table", "state", "--catalog", "local", "--personal_catalog", "localpersonal"]


class Puts:
    def __init__(self) -> None:
        self.items: list[dict[str, Any]] = []

    def put_item(self, **kwargs: Any) -> None:
        self.items.append(kwargs)

    def body(self) -> dict[str, Any]:
        return dict(json.loads(self.items[-1]["Item"]["body"]["S"]))


def test_the_job_writes_the_fixture_step_and_its_parts(spark: SparkSession) -> None:
    fixtures.load_cube(spark, "local.ceap.ds_fxe__cube", "cube_place_hour_day")
    puts = Puts()
    written = job.run(["--dataset_id", "fxe", *ARGS], puts, spark)
    table = spark.table(finder_table("local", "fxe", "changes"))
    assert table.count() == written > 0
    month = table.where((sf.col("grain") == "month") & (sf.col("row_kind") == "change"))
    rides = month.where(sf.col("measure") == "rides").collect()
    assert [str(r["at"]) for r in rides] == ["2015-09-01"]
    parts = table.where(
        (sf.col("row_kind") == "count_part")
        & (sf.col("grain") == "month")
        & (sf.col("dimension") == "place")
    ).collect()
    assert sum(p["part"] for p in parts) == pytest.approx(
        rides[0]["after"] - rides[0]["before"], abs=COUNT_TOLERANCE
    )
    body = puts.body()
    assert body["state"] == "succeeded" and body["judge"]["name"] == "move"
    assert body["judge"]["passed"] and body["rows"] == written


def test_the_job_reads_the_cube_plan_for_a_transaction_cube(spark: SparkSession) -> None:
    fixtures.load_cube(spark, "local.ceap.ds_fxt__cube", "cube_day")
    plan = {"dataset": "fxt", "version": fixtures.VERSION, "rows": 1, "shape": "transaction"}
    puts = Puts()
    job.run(["--dataset_id", "fxt", "--plan", json.dumps(plan), *ARGS], puts, spark)
    assert puts.body()["state"] == "succeeded"


def test_the_job_skips_a_cube_with_no_calendar_day(spark: SparkSession) -> None:
    cells = spark.read.parquet(str(fixtures.DIR / "cube_day.parquet"))
    cells.withColumn("grain", sf.lit("type")).writeTo("local.ceap.ds_fxs__cube").using(
        "iceberg"
    ).tableProperty(fixtures.NO_VECTOR, "false").createOrReplace()
    puts = Puts()
    assert job.run(["--dataset_id", "fxs", *ARGS], puts, spark) == 0
    assert puts.body()["skip"] == job.NO_TIME
    assert not spark.catalog.tableExists(finder_table("local", "fxs", "changes"))


def test_the_job_reads_no_change_in_how_many_weather_readings_there_are(spark: SparkSession) -> None:
    cells = spark.read.parquet(str(fixtures.DIR / "cube_day.parquet"))
    cells.withColumn("grain", sf.lit("base")).writeTo("local.ceap.ds_fxw__cube").using(
        "iceberg"
    ).tableProperty(fixtures.NO_VECTOR, "false").createOrReplace()
    plan = {"dataset": "fxw", "version": fixtures.VERSION, "rows": 1, "shape": "measurement"}
    puts = Puts()
    assert job.run(["--dataset_id", "fxw", "--plan", json.dumps(plan), *ARGS], puts, spark) == 0
    assert puts.body()["skip"] == job.READINGS
