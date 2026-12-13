import io
import json
import tarfile
from collections.abc import Mapping, Sequence
from datetime import date
from typing import Any

import pytest
from pyspark.sql import Row, SparkSession

from ceap_jobs.score.job import (
    ChampionRef,
    XGBoostScorer,
    list_score_columns,
    parse_args,
    publish_online,
    read_champion,
    report_skipped,
    score_gaps,
    score_program,
    watch_drift,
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
    scored = score_gaps(olist, PROGRAM, champion, RUN_DAY, DelayScorer())
    scores = scored.frame
    rows = scores.collect()
    assert len(rows) == 50
    assert all(
        r["model_version"] == 3 and 0 < r["score"] <= 1 and r["day"] == RUN_DAY for r in rows
    )
    assert write_scores(scores, PROGRAM.table("scores_review_request")) == 50
    db = OnlineDb(
        [{"subject": {"S": r["subject"]}, "score": {"N": repr(r["score"])}} for r in rows]
    )
    agreement = publish_online(db, "t", "review-request", scored, RUN_DAY)
    assert agreement == {"pairs": 50, "agreed": 50, "share": 1.0, "leaveShadow": True}
    assert sum(len(w["t"]) for w in db.writes) == 50
    columns = {c: 100.0 for c in scored.columns}
    train = olist.createDataFrame([Row(**columns, day=RUN_DAY) for _ in range(20)])
    train.writeTo(PROGRAM.table("features_review_request")).using("iceberg").createOrReplace()
    events = SentEvents()
    args = parse_args(["--programs_json", "[]", "--state_table", "t", "--bus_name", "b", "--drift"])
    args.events = events
    assert watch_drift(olist, db, args, PROGRAM, scored)
    assert events.sent[0]["DetailType"] == "ModelDrifted"


class SentEvents:
    def __init__(self) -> None:
        self.sent: list[dict[str, Any]] = []

    def put_events(self, **kwargs: Any) -> Any:
        self.sent.extend(kwargs["Entries"])
        return {}


class OnlineDb:
    def __init__(self, items: list[dict[str, Any]]) -> None:
        self.items = items
        self.writes: list[dict[str, Any]] = []
        self.puts: list[dict[str, Any]] = []

    def batch_write_item(self, **kwargs: Any) -> Any:
        self.writes.append(kwargs["RequestItems"])
        return {}

    def put_item(self, **kwargs: Any) -> Any:
        self.puts.append(kwargs)

    def query(self, **kwargs: Any) -> Any:
        return {"Items": self.items}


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
