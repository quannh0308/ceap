import json
from collections.abc import Iterator
from datetime import datetime
from typing import Any

import boto3
import pytest
from moto import mock_aws
from pyspark.sql import SparkSession

from ceap_jobs.gaps.job import GapError, read_program, run
from tests.gaps.conftest import template_dir

KNOWN = {"catalog-fill": 57, "review-request": 751}
RUN_ID = "01JF3Q8M6Y4K2T9W0B5N7C1D2G"
TABLE = "ceap-test-state"
BUS = "ceap-test"


class RecordingEvents:
    def __init__(self, client: Any) -> None:
        self.client = client
        self.sent: list[dict[str, Any]] = []

    def put_events(self, **kwargs: Any) -> Any:
        self.sent.extend(kwargs["Entries"])
        return self.client.put_events(**kwargs)


class FailingEvents:
    def put_events(self, **kwargs: Any) -> Any:
        return {"FailedEntryCount": 1, "Entries": [{"ErrorCode": "InternalFailure"}]}


@pytest.fixture
def aws() -> Iterator[tuple[Any, RecordingEvents]]:
    with mock_aws():
        db = boto3.client("dynamodb", region_name="eu-west-1")
        db.create_table(
            TableName=TABLE,
            KeySchema=[
                {"AttributeName": "pk", "KeyType": "HASH"},
                {"AttributeName": "sk", "KeyType": "RANGE"},
            ],
            AttributeDefinitions=[{"AttributeName": n, "AttributeType": "S"} for n in ("pk", "sk")],
            BillingMode="PAY_PER_REQUEST",
        )
        events = boto3.client("events", region_name="eu-west-1")
        events.create_event_bus(Name=BUS)
        yield db, RecordingEvents(events)


def store_template(db: Any, name: str, version: int) -> None:
    spec = (template_dir(name) / "program.yaml").read_text(encoding="utf-8")
    subject = next(line.split(": ")[1] for line in spec.splitlines() if line.startswith("subject:"))
    raw_sql = (template_dir(name) / "gaps.sql").read_text(encoding="utf-8")
    sql = raw_sql.replace("{{subject}}", subject)
    dataset = next(line.split(": ")[1] for line in spec.splitlines() if line.startswith("dataset:"))
    item = {"specYaml": spec, "gapsSql": sql, "datasetId": dataset}
    db.put_item(
        TableName=TABLE,
        Item={"pk": {"S": f"PROGRAM#{name}"}, "sk": {"S": f"VERSION#{version:06d}"}}
        | {k: {"S": v} for k, v in item.items()},
    )


def build_args(name: str, run_day: str = "2011-03-01", run_id: str = RUN_ID) -> list[str]:
    return [
        *("--run_id", run_id, "--program", name, "--version", "2", "--dataset_version", "1"),
        *("--run_day", run_day, "--state_table", TABLE, "--bus_name", BUS, "--catalog", "local"),
    ]


@pytest.mark.parametrize("name", ["catalog-fill", "review-request"])
def test_run_writes_the_gaps_and_emits_gaps_found(
    spark: SparkSession, datasets: dict[str, str], aws: tuple[Any, RecordingEvents], name: str
) -> None:
    db, events = aws
    store_template(db, name, 2)
    summary = run(build_args(name), db, events)
    assert summary.gaps == KNOWN[name]
    [entry] = events.sent
    assert (entry["Source"], entry["DetailType"], entry["EventBusName"]) == (
        "ceap",
        "GapsFound",
        BUS,
    )
    detail = json.loads(entry["Detail"])
    assert detail["gaps"] == KNOWN[name]
    assert detail["eligibleGaps"] == summary.eligible_gaps
    assert detail | {"gaps": 0} == detail | {
        "runId": RUN_ID,
        "programId": name,
        "programVersion": 2,
        "mode": "dry_run",
        "runDay": "2011-03-01",
        "gaps": 0,
    }
    stored = spark.table("local.ceap.gaps").where(f"run_id = '{RUN_ID}' AND program = '{name}'")
    assert stored.count() == KNOWN[name]


def test_run_applies_the_cooldown_from_executed_actions(
    spark: SparkSession, datasets: dict[str, str], aws: tuple[Any, RecordingEvents]
) -> None:
    db, events = aws
    store_template(db, "review-request", 2)
    unreviewed = "review_score IS NULL AND order_status = 'delivered'"
    order = spark.table(datasets["olist_orders"]).where(unreviewed).first()
    assert order is not None
    row = ("review-request", order["order_id"], False, "executed", datetime(2019, 1, 1, 9))
    schema = "program string, subject string, dry_run boolean, status string, executed_at timestamp"
    spark.createDataFrame([row], schema).writeTo("local.ceap.actions").createOrReplace()
    run(build_args("review-request", "2019-01-10", "01JF3Q8M6Y4K2T9W0B5N7C1D2H"), db, events)
    gaps = spark.table("local.ceap.gaps").where("run_id = '01JF3Q8M6Y4K2T9W0B5N7C1D2H'")
    [cooled] = gaps.where("excluded_reason = 'cooldown'").collect()
    assert cooled["subject"] == order["order_id"]
    spark.sql("DROP TABLE local.ceap.actions")


def test_run_fails_with_gap_sql_error_when_spark_fails_at_run_time(
    spark: SparkSession, datasets: dict[str, str], aws: tuple[Any, RecordingEvents]
) -> None:
    db, events = aws
    sql = "SELECT CAST('x' AS INT) / 0 AS subject, 'f' AS field FROM {{dataset}}"
    spec = "program: bad-sql\ndataset: online_retail\neligibility:\n  exclude: []\n"
    db.put_item(
        TableName=TABLE,
        Item={"pk": {"S": "PROGRAM#bad-sql"}, "sk": {"S": "VERSION#000002"}}
        | {"specYaml": {"S": spec}, "gapsSql": {"S": sql}, "datasetId": {"S": "online_retail"}},
    )
    spark.conf.set("spark.sql.ansi.enabled", "true")
    try:
        with pytest.raises(GapError) as caught:
            run(build_args("bad-sql"), db, events)
    finally:
        spark.conf.set("spark.sql.ansi.enabled", "false")
    assert caught.value.code == "gap_sql_error"
    assert events.sent == []


def test_read_program_reports_a_missing_version(aws: tuple[Any, RecordingEvents]) -> None:
    db, _ = aws
    with pytest.raises(GapError) as caught:
        read_program(db, TABLE, "catalog-fill", 9)
    assert caught.value.code == "program_not_found"


def test_run_fails_when_the_event_is_not_sent(
    spark: SparkSession, datasets: dict[str, str], aws: tuple[Any, RecordingEvents]
) -> None:
    db, _ = aws
    store_template(db, "catalog-fill", 2)
    with pytest.raises(GapError) as caught:
        run(build_args("catalog-fill", run_id="01JF3Q8M6Y4K2T9W0B5N7C1D2J"), db, FailingEvents())
    assert caught.value.code == "event_failed"
