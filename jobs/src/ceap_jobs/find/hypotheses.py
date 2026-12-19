import json
from typing import Any, Protocol

from pyspark.sql import SparkSession

from ceap_jobs.find.common import (
    BODIES,
    Judge,
    Run,
    StateTable,
    open_session,
    parse_run,
    record_run,
    spark_schema,
    write_finder,
)

FINDER = "hypotheses"
PREFIX = "hypotheses/"


class ObjectStore(Protocol):
    def get_object(self, **kwargs: Any) -> Any: ...


class BadSourceError(ValueError):
    pass


def source_key(run: Run) -> str:
    return f"{PREFIX}{run.dataset}/{run.version:06d}/{run.run_id}.json"


def read_doc(s3: ObjectStore, bucket: str, key: str) -> dict[str, Any]:
    body = s3.get_object(Bucket=bucket, Key=key)["Body"].read()
    doc = json.loads(body)
    if not isinstance(doc, dict) or not isinstance(doc.get("items"), list):
        raise BadSourceError(f"s3://{bucket}/{key} holds no items list")
    return doc


def read_judge(doc: dict[str, Any]) -> Judge:
    j = doc.get("judge") or {}
    return Judge(
        str(j.get("name", "")),
        float(j.get("value", 0)),
        float(j.get("bar", 0)),
        bool(j.get("passed", False)),
    )


def to_row(item: dict[str, Any]) -> tuple[Any, ...]:
    checks = item.get("checks", [])
    row = {
        **item,
        "checks": checks if isinstance(checks, str) else json.dumps(checks, sort_keys=True),
    }
    return tuple(typed(row.get(n), t) for n, t in BODIES[FINDER])


def typed(value: Any, kind: str) -> Any:
    if kind == "double" and isinstance(value, int) and not isinstance(value, bool):
        return float(value)
    return value


def load(spark: SparkSession, run: Run, doc: dict[str, Any]) -> int:
    rows = [to_row(i) for i in doc["items"]]
    df = spark.createDataFrame(rows, schema=spark_schema(BODIES[FINDER]))
    return write_finder(spark, df, run, read_judge(doc))


def run(argv: list[str], db: StateTable, s3: ObjectStore, spark: SparkSession | None = None) -> int:
    job_run, args = parse_run(argv, FINDER)
    doc = read_doc(s3, args.artifacts_bucket, source_key(job_run))
    session = spark or open_session(job_run, args)
    rows = load(session, job_run, doc)
    record_run(db, job_run, read_judge(doc), rows)
    return rows
