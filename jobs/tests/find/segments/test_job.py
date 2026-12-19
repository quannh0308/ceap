import json
from typing import Any

import pandas as pd
from pyspark.sql import SparkSession

from ceap_jobs.find.common import BODIES, STAMP, finder_table
from ceap_jobs.find.segments import job
from tests.find import fixtures


class Puts:
    def __init__(self) -> None:
        self.items: list[dict[str, Any]] = []

    def put_item(self, **kwargs: Any) -> None:
        self.items.append(kwargs)

    def body(self) -> dict[str, Any]:
        return dict(json.loads(self.items[-1]["Item"]["body"]["S"]))


def args(dataset: str, personal: bool = False) -> list[str]:
    return [
        *("--dataset_id", dataset, "--dataset_version", str(fixtures.VERSION)),
        *("--run_id", "r1", "--state_table", "state", "--code_version", "abc"),
        *("--catalog", "local", "--personal_catalog", "localpersonal"),
        *("--personal_key", "true" if personal else "false"),
    ]


def test_cards_get_three_stable_named_groups_and_their_members(spark: SparkSession) -> None:
    fixtures.load_table(spark, "local.ceap.ds_fxs__profiles", "profiles")
    puts = Puts()
    rows = job.run(args("fxs"), puts, spark)
    out = spark.table(finder_table("local", "fxs", "segments"))
    groups = out.where("row_kind = 'group'").orderBy("group_id").collect()
    assert rows == 3 + fixtures.CARDS
    assert out.columns == [n for n, _ in STAMP + BODIES["segments"]]
    assert [g["group_id"] for g in groups] == [0, 1, 2]
    assert all(g["size"] >= 20 and g["k"] == 3 and g["name"] for g in groups)
    assert sum(g["size"] for g in groups) == fixtures.CARDS
    assert set(json.loads(groups[0]["centre"])) == {"chip_share", "grocery_share", "night_share"}
    assert out.where("row_kind = 'member'").select("entity_key").distinct().count() == 120
    assert groups[0]["judge_name"] == "ari" and groups[0]["judge_passed"] is True
    assert puts.body()["state"] == "succeeded"
    assert puts.body()["judge"]["value"] >= 0.8


def test_a_personal_key_writes_sizes_and_centres_only(spark: SparkSession) -> None:
    fixtures.load_table(spark, "localpersonal.ceap.ds_fxsp__profiles", "profiles")
    rows = job.run(args("fxsp", personal=True), Puts(), spark)
    shared = spark.table(finder_table("local", "fxsp", "segments"))
    personal = spark.table(finder_table("localpersonal", "fxsp", "segments"))
    assert rows == 3
    for table in (shared, personal):
        assert table.where("entity_key IS NOT NULL OR row_kind = 'member'").count() == 0
        assert table.count() == 3


def test_no_profiles_table_is_a_skip_with_a_reason(spark: SparkSession) -> None:
    puts = Puts()
    assert job.run(args("fxnone"), puts, spark) == 0
    assert puts.body()["state"] == "skipped"
    assert puts.body()["skip"] == job.NO_PROFILES
    assert not spark.catalog.tableExists(finder_table("local", "fxnone", "segments"))


def test_too_few_entities_is_a_skip_with_a_reason(spark: SparkSession) -> None:
    few = spark.read.parquet(str(fixtures.DIR / "profiles.parquet"))
    few = few.where("entity_key < 'card-020'")
    few.writeTo("local.ceap.ds_fxfew__profiles").createOrReplace()
    puts = Puts()
    assert job.run(args("fxfew"), puts, spark) == 0
    assert puts.body()["skip"] == "No groups: 20 cards, groups need at least 30."


def test_a_kind_that_cannot_split_says_why() -> None:
    rows = [{"entity_key": f"z{i}", "measure": "rides", "value": float(i % 7)} for i in range(40)]
    outcome = job.segment_kind("zone", pd.DataFrame(rows), personal=False)
    assert outcome.skip == "No groups: no split of 40 zones into 3 to 8 groups keeps 20 in each."
    flat = pd.DataFrame(
        [{"entity_key": f"z{i}", "measure": "rides", "value": 1.0} for i in range(40)]
    )
    assert job.segment_kind("zone", flat, False).skip == "No groups: no zone measure varies."
