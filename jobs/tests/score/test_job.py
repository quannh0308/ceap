import io
import json
import tarfile
from collections.abc import Mapping, Sequence
from datetime import date
from typing import Any

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.score.job import (
    ChampionRef,
    XGBoostScorer,
    list_score_columns,
    parse_args,
    read_champion,
    report_skipped,
    score_gaps,
    score_program,
    write_scores,
)
from tests.features.olist import PROGRAM, load_olist

RUN_DAY = date(2018, 10, 1)


class DelayScorer:
    def predict(self, rows: Sequence[Mapping[str, Any]], columns: Sequence[str]) -> list[float]:
        assert "avg_delay_days" in columns
        return [1 / (1 + float(r.get("avg_delay_days") or 0.0)) for r in rows]


class FakeDB:
    def __init__(self, items: dict[str, dict[str, Any]]) -> None:
        self.items = items

    def get_item(self, **kwargs: Any) -> dict[str, Any]:
        return {"Item": self.items.get(kwargs["Key"]["sk"]["S"])}


class FakeS3:
    def get_object(self, **kwargs: Any) -> dict[str, Any]:
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode="w:gz") as tar:
            data = b"model"
            info = tarfile.TarInfo("xgboost-model")
            info.size = len(data)
            tar.addfile(info, io.BytesIO(data))
        return {"Body": io.BytesIO(buf.getvalue())}


@pytest.fixture(scope="module")
def olist(spark: SparkSession) -> SparkSession:
    load_olist(spark)
    gaps = spark.table(PROGRAM.table("actions")).selectExpr(
        "'review-request' AS program", "date '2018-09-30' AS run_day", "subject"
    )
    gaps.limit(50).writeTo(PROGRAM.table("gaps")).using("iceberg").createOrReplace()
    return spark


def test_score_gaps_scores_the_latest_run_subjects(olist: SparkSession) -> None:
    champion = ChampionRef("response-propensity", 3, "s3://b/k")
    scores = score_gaps(olist, PROGRAM, champion, RUN_DAY, DelayScorer())
    rows = scores.collect()
    assert len(rows) == 50
    assert all(
        r["model_version"] == 3 and 0 < r["score"] <= 1 and r["day"] == RUN_DAY for r in rows
    )
    assert write_scores(scores, PROGRAM.table("scores_review_request")) == 50


def test_read_champion() -> None:
    db = FakeDB(
        {
            "CHAMPION": {"version": {"N": "2"}},
            "VERSION#000002": {"artifactUri": {"S": "s3://b/m.tar.gz"}},
        }
    )
    assert read_champion(db, "t", "m") == ChampionRef("m", 2, "s3://b/m.tar.gz")
    assert read_champion(FakeDB({}), "t", "m") is None
    assert read_champion(FakeDB({"CHAMPION": {"version": {"N": "2"}}}), "t", "m") is None


def test_score_program_skips_without_a_champion(
    olist: SparkSession, capsys: pytest.CaptureFixture[str]
) -> None:
    args = parse_args(["--programs_json", "[]", "--state_table", "t"])
    spec = {
        "program": "review-request",
        "model": "response-propensity",
        "dataset": "d",
        "featuresSql": "q",
    }
    assert score_program(olist, FakeDB({}), FakeS3(), args, spec) == 0
    assert json.loads(capsys.readouterr().out)["ScoringSkipped"] == 1


def test_report_skipped_emits_the_metric(capsys: pytest.CaptureFixture[str]) -> None:
    report_skipped("p", "m")
    assert json.loads(capsys.readouterr().out)["_aws"]["CloudWatchMetrics"][0]["Metrics"] == [
        {"Name": "ScoringSkipped"}
    ]


def test_list_score_columns_matches_the_training_columns() -> None:
    cols = ["subject", "n_events", "days_since_last", "avg_x", "label", "last_event_time"]
    assert list_score_columns(cols) == ["n_events", "days_since_last", "avg_x"]


def test_xgboost_scorer_reads_the_archive() -> None:
    assert XGBoostScorer(FakeS3(), "s3://b/k").archive
