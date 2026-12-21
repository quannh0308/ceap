import io
import json
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

import pandas as pd
import pyarrow.parquet as pq
import pytest
from pyspark.sql import SparkSession

from ceap_jobs.find import hypotheses
from ceap_jobs.find.common import (
    BODIES,
    FINDERS,
    PROFILE_COLUMNS,
    STAMP,
    Judge,
    Run,
    finder_table,
    parse_run,
    read_grain,
    read_profiles,
    record_run,
    run_item,
    write_finder,
    write_profiles,
)
from tests.find import fixtures

ARGS = ["--dataset_id", "nyc_yellow", "--dataset_version", "3", "--run_id", "r1"]
ARGS += ["--state_table", "ceap-dev-state", "--catalog", "local"]
ARGS += ["--personal_catalog", "localpersonal"]


def make_run(finder: str, personal: bool = False, dataset: str = "fx") -> Run:
    return Run(dataset, 3, finder, "r1", "abc", "local", "localpersonal", "state", personal)


class Puts:
    def __init__(self) -> None:
        self.items: list[dict[str, Any]] = []

    def put_item(self, **kwargs: Any) -> None:
        self.items.append(kwargs)


class Objects:
    def __init__(self, body: dict[str, Any]) -> None:
        self.body = json.dumps(body).encode()
        self.keys: list[str] = []

    def get_object(self, **kwargs: Any) -> dict[str, Any]:
        self.keys.append(kwargs["Key"])
        return {"Body": io.BytesIO(self.body)}


def test_parse_run_reads_the_common_arguments() -> None:
    run, args = parse_run([*ARGS, "--personal_key", "true", "--extra", "x"], "segments")
    assert (run.dataset, run.version, run.run_id, run.personal) == ("nyc_yellow", 3, "r1", True)
    assert args.artifacts_bucket == ""


def test_parse_run_refuses_a_bad_dataset_id() -> None:
    with pytest.raises(ValueError):
        parse_run(["--dataset_id", "../x", *ARGS[2:]], "forecast")


def test_judges_pass_on_their_side_of_the_bar() -> None:
    assert Judge.at_least("recall", 0.8, 0.8).passed
    assert not Judge.at_least("recall", 0.79, 0.8).passed
    assert Judge.at_most("move", 1, 1).passed
    assert not Judge.at_most("move", 2, 1).passed


def test_finder_tables_are_named_per_dataset() -> None:
    assert finder_table("c", "nyc_yellow", "forecast") == "c.ceap.ds_nyc_yellow__find_forecast"
    assert finder_table("c", "nyc_yellow", "hypotheses") == "c.ceap.ds_nyc_yellow__hypotheses"
    assert set(BODIES) == {*FINDERS, "forecast_replay", "hypotheses"}


def test_the_run_record_holds_the_judge_and_the_skip_reason() -> None:
    at = datetime(2026, 12, 19, 14, tzinfo=UTC)
    item = run_item(make_run("forecast"), Judge("wape_gain", 0.12, 0.1, True), 40, at)
    assert item["pk"]["S"] == "MODELRUN#fx"
    assert item["sk"]["S"] == "VERSION#000003#forecast#r1"
    body = json.loads(item["body"]["S"])
    assert body["judge"] == {"name": "wape_gain", "value": 0.12, "bar": 0.1, "passed": True}
    assert body["state"] == "succeeded"
    skipped = json.loads(
        run_item(make_run("changes"), None, 0, at, "No change finder.")["body"]["S"]
    )
    assert (skipped["state"], skipped["skip"]) == ("skipped", "No change finder.")
    assert "judge" not in skipped


def test_record_run_puts_one_item_in_the_state_table() -> None:
    puts = Puts()
    record_run(puts, make_run("forecast"), None, 0, "No forecast: this data has no time column.")
    assert puts.items[0]["TableName"] == "state"


def test_read_grain_reads_one_grain_of_one_version(spark: SparkSession) -> None:
    fixtures.load_cube(spark, "local.ceap.ds_fxg__cube", "cube_place_hour_day", "cube_day")
    run = make_run("forecast", dataset="fxg")
    cells = read_grain(spark, run, "place_hour_day")
    assert cells.count() == fixtures.WEEKS * 7 * len(fixtures.ZONES) * 24
    assert read_grain(spark, run, "day").count() == 400


def test_member_keys_of_a_personal_key_stay_in_the_personal_catalog(spark: SparkSession) -> None:
    run = make_run("segments", personal=True, dataset="fxp")
    rows = spark.read.parquet(str(fixtures.DIR / "find_segments.parquet")).drop(
        *[n for n, _ in STAMP]
    )
    written = write_finder(spark, rows, run, Judge("ari", 0.9, 0.8, True))
    shared = spark.table(finder_table("local", "fxp", "segments"))
    personal = spark.table(finder_table("localpersonal", "fxp", "segments"))
    assert written == 1
    assert shared.where("entity_key IS NOT NULL").count() == 0
    assert personal.where("entity_key = 'card-000'").count() == 1
    assert shared.columns == [n for n, _ in STAMP + BODIES["segments"]]
    assert shared.collect()[0]["judge_passed"] is True


def test_a_new_version_never_overwrites_an_older_one(spark: SparkSession) -> None:
    rows = spark.read.parquet(str(fixtures.DIR / "find_changes.parquet")).drop(
        *[n for n, _ in STAMP]
    )
    old = make_run("changes", dataset="fxv")
    write_finder(spark, rows, old, Judge("move", 0, 1, True))
    write_finder(spark, rows, Run(**{**old.__dict__, "version": 4}), Judge("move", 0, 1, True))
    write_finder(spark, rows.limit(1), old, Judge("move", 0, 1, True))
    table = spark.table(finder_table("local", "fxv", "changes"))
    counts = {
        r["_dataset_version"]: r["count"]
        for r in table.groupBy("_dataset_version").count().collect()
    }
    assert counts == {3: 1, 4: 2}


def test_profiles_of_a_personal_key_go_to_the_personal_catalog(spark: SparkSession) -> None:
    run = make_run("profiles", personal=True, dataset="fxr")
    profiles = spark.read.parquet(str(fixtures.DIR / "profiles.parquet"))
    body = profiles.select("entity_kind", "entity_key", "measure", "value")
    assert write_profiles(spark, body, run) == fixtures.CARDS * 3
    assert not spark.catalog.tableExists("local.ceap.ds_fxr__profiles")
    assert read_profiles(spark, run).columns == [n for n, _ in PROFILE_COLUMNS]


def test_the_hypotheses_job_loads_the_analyst_record(spark: SparkSession) -> None:
    item = {
        "hypothesis_id": "h1",
        "claim": "c",
        "kind": "trend",
        "checks": [{"plan": {}}],
        "verdict": "repeat",
        "effect": 0,
        "min_effect": 0.05,
        "novel": False,
    }
    objects = Objects(
        {"judge": {"name": "trap_held", "value": 0, "bar": 0, "passed": True}, "items": [item]}
    )
    puts = Puts()
    args = ["--dataset_id", "fxh", *ARGS[2:], "--artifacts_bucket", "art"]
    assert hypotheses.run(args, puts, objects, spark) == 1
    assert objects.keys == ["hypotheses/fxh/000003/r1.json"]
    row = spark.table(finder_table("local", "fxh", "hypotheses")).collect()[0]
    assert (row["verdict"], json.loads(row["checks"])) == ("repeat", [{"plan": {}}])
    assert row["effect"] == 0.0
    assert json.loads(puts.items[0]["Item"]["body"]["S"])["judge"]["passed"] is True


def test_the_hypotheses_job_refuses_a_record_with_no_items() -> None:
    with pytest.raises(hypotheses.BadSourceError):
        hypotheses.read_doc(Objects({"judge": {}}), "art", "k")


@pytest.mark.parametrize(
    "name", ["find_forecast", "find_segments", "find_anomalies", "find_changes", "find_hypotheses"]
)
def test_output_fixtures_hold_the_finder_schema(name: str) -> None:
    finder = name.removeprefix("find_")
    schema = pq.read_schema(fixtures.DIR / f"{name}.parquet")
    assert schema.names == [n for n, _ in STAMP + BODIES[finder]]


def test_fixtures_are_what_the_generator_writes(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    committed = {p.name: p for p in fixtures.DIR.glob("*.parquet")}
    monkeypatch.setattr(fixtures, "DIR", tmp_path)
    fixtures.write_all()
    for name, path in committed.items():
        pd.testing.assert_frame_equal(pd.read_parquet(path), pd.read_parquet(tmp_path / name))
    assert (tmp_path / "facts.json").read_text() == (
        Path(committed["profiles.parquet"]).parent / "facts.json"
    ).read_text()


def test_a_table_another_run_created_first_is_written_not_failed(
    spark: SparkSession, monkeypatch: pytest.MonkeyPatch
) -> None:
    rows = spark.read.parquet(str(fixtures.DIR / "find_changes.parquet")).drop(
        *[n for n, _ in STAMP]
    )
    run = make_run("changes", dataset="fxrace")
    write_finder(spark, rows.limit(1), run, Judge("move", 0, 1, True))
    seen = spark.catalog.tableExists
    calls: list[str] = []

    def first_miss(name: str) -> bool:
        calls.append(name)
        return len(calls) > 1 and seen(name)

    monkeypatch.setattr(spark.catalog, "tableExists", first_miss)
    write_finder(spark, rows, run, Judge("move", 0, 1, True))
    monkeypatch.undo()
    assert spark.table(finder_table("local", "fxrace", "changes")).count() == rows.count()
