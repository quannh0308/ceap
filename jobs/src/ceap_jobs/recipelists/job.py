"""Writes one score run's target list and rejects into the recipe's lake tables.

The send block hands over a manifest under executions/<run>/send/. The snapshots it names stay
the hand-over between blocks, and the lake tables are where lists are kept and read. A person list
goes to the personal table bucket.
"""

import argparse
import json
import re
from datetime import UTC, date, datetime, timedelta
from typing import Any, Protocol

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf
from pyspark.sql import types as st

from ceap_jobs.session import Catalog, build_session

NAMESPACE = "ceap"
REJECTS_KEEP_DAYS = 90
TABLE = re.compile(r"^ds_[a-z0-9_]{1,80}__(targets|rejects)_[a-z0-9_]{1,64}$")
RUN = re.compile(r"^[A-Za-z0-9_-]{1,80}$")
KEY = re.compile(r"^executions/[A-Za-z0-9_./-]{1,200}\.json$")

TARGETS = st.StructType(
    [
        st.StructField("list_date", st.DateType(), False),
        st.StructField("recipe_version", st.IntegerType(), False),
        st.StructField("model_version", st.IntegerType(), False),
        st.StructField("run_id", st.StringType(), False),
        st.StructField("trigger", st.StringType(), False),
        st.StructField("unit_kind", st.StringType(), False),
        st.StructField("unit_key", st.StringType(), False),
        st.StructField("arm", st.StringType(), False),
        st.StructField("score", st.DoubleType(), True),
        st.StructField("rank", st.IntegerType(), True),
        st.StructField("reason", st.StringType(), True),
        st.StructField("practice", st.BooleanType(), False),
        st.StructField("sent_at", st.TimestampType(), True),
        st.StructField("send_status", st.StringType(), True),
        st.StructField("drop_reason", st.StringType(), True),
    ]
)

REJECTS = st.StructType(
    [
        st.StructField("list_date", st.DateType(), False),
        st.StructField("recipe_version", st.IntegerType(), False),
        st.StructField("run_id", st.StringType(), False),
        st.StructField("unit_kind", st.StringType(), False),
        st.StructField("unit_key", st.StringType(), False),
        st.StructField("reason", st.StringType(), False),
    ]
)


class Objects(Protocol):
    def get_object(self, **kwargs: Any) -> Any: ...


class StateTable(Protocol):
    def update_item(self, **kwargs: Any) -> Any: ...


def check_manifest(m: dict[str, Any]) -> dict[str, Any]:
    for name in ("targetsTable", "rejectsTable"):
        if not TABLE.match(m[name]):
            raise ValueError(f"{name} {m[name]!r} is not a target list or rejects table")
    if not RUN.match(m["runId"]):
        raise ValueError(f"run id {m['runId']!r} is not a run id")
    for name in ("listKey", "rejectsKey"):
        if m.get(name) and not KEY.match(m[name]):
            raise ValueError(f"{name} {m[name]!r} is not a run snapshot")
    date.fromisoformat(m["listDate"])
    return m


def read_units(s3: Objects, bucket: str, key: str | None) -> list[dict[str, Any]]:
    if not key:
        return []
    try:
        body = s3.get_object(Bucket=bucket, Key=key)["Body"].read()
    except Exception as e:
        if "NoSuchKey" in type(e).__name__ or "NoSuchKey" in str(e):
            return []
        raise
    units: list[dict[str, Any]] = json.loads(body).get("units") or []
    return units


def sent_at(u: dict[str, Any]) -> datetime | None:
    raw = u.get("sentAt")
    if not raw:
        return None
    return datetime.fromisoformat(raw.replace("Z", "+00:00")).astimezone(UTC).replace(tzinfo=None)


def target_rows(m: dict[str, Any], units: list[dict[str, Any]]) -> list[tuple[Any, ...]]:
    day = date.fromisoformat(m["listDate"])
    out = []
    for u in units:
        holdout = u.get("arm") != "treated"
        out.append(
            (
                day,
                int(m["recipeVersion"]),
                int(m["modelVersion"]),
                m["runId"],
                m["trigger"],
                m["unitKind"],
                u["unitKey"],
                u.get("arm") or "holdout",
                float(u.get("score") or 0.0),
                None if holdout or not u.get("rank") else int(u["rank"]),
                u.get("reason") or None,
                bool(m["practice"]),
                None if holdout else sent_at(u),
                u.get("sendStatus") or None,
                u.get("dropReason") or None,
            )
        )
    return out


def reject_rows(m: dict[str, Any], units: list[dict[str, Any]]) -> list[tuple[Any, ...]]:
    day = date.fromisoformat(m["listDate"])
    return [
        (
            day,
            int(m["recipeVersion"]),
            m["runId"],
            m["unitKind"],
            u["unitKey"],
            u.get("reason") or "",
        )
        for u in units
    ]


def ensure_table(spark: SparkSession, table: str, schema: st.StructType) -> None:
    if not spark.catalog.tableExists(table):
        spark.createDataFrame([], schema).writeTo(table).using("iceberg").partitionedBy(
            sf.col("list_date")
        ).create()


def write_targets(spark: SparkSession, table: str, rows: DataFrame) -> None:
    ensure_table(spark, table, TARGETS)
    rows.createOrReplaceTempView("incoming_targets")
    spark.sql(
        f"MERGE INTO {table} t USING incoming_targets s "
        "ON t.run_id = s.run_id AND t.unit_key = s.unit_key AND t.arm = s.arm "
        "WHEN MATCHED THEN UPDATE SET * WHEN NOT MATCHED THEN INSERT *"
    )


def write_rejects(
    spark: SparkSession, table: str, rows: DataFrame, run_id: str, keep_from: date
) -> None:
    ensure_table(spark, table, REJECTS)
    spark.sql(f"DELETE FROM {table} WHERE run_id = '{run_id}' OR list_date < DATE '{keep_from}'")
    rows.writeTo(table).append()


def lake_counts(spark: SparkSession, table: str, run_id: str) -> dict[str, int]:
    rows = spark.sql(
        f"SELECT arm, send_status, count(*) AS n FROM {table} "
        f"WHERE run_id = '{run_id}' GROUP BY arm, send_status"
    ).collect()
    counts = {"treated": 0, "holdout": 0, "sent": 0}
    for r in rows:
        counts["treated" if r["arm"] == "treated" else "holdout"] += r["n"]
        if r["send_status"] == "delivered":
            counts["sent"] += r["n"]
    return counts


def mark_list(db: StateTable, state_table: str, m: dict[str, Any], counts: dict[str, int]) -> None:
    at = datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")
    db.update_item(
        TableName=state_table,
        Key={
            "pk": {"S": f"TARGETS#{m['recipeId']}"},
            "sk": {"S": f"LIST#{m['listDate']}#{m['runId']}"},
        },
        UpdateExpression="SET lakeTable = :t, lakeAt = :a, lakeTreated = :tr, "
        "lakeHoldout = :h, lakeSent = :s",
        ConditionExpression="attribute_exists(pk)",
        ExpressionAttributeValues={
            ":t": {"S": m["targetsTable"]},
            ":a": {"S": at},
            ":tr": {"N": str(counts["treated"])},
            ":h": {"N": str(counts["holdout"])},
            ":s": {"N": str(counts["sent"])},
        },
    )


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-recipe-lists")
    parser.add_argument("--manifest_key", required=True)
    parser.add_argument("--artifacts_bucket", required=True)
    parser.add_argument("--state_table", required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    parser.add_argument("--personal_catalog", default="personal")
    parser.add_argument("--personal_catalog_id")
    args, _ = parser.parse_known_args(argv)
    if not KEY.match(args.manifest_key):
        raise ValueError(f"manifest {args.manifest_key!r} is not a run snapshot")
    return args


def run(
    argv: list[str], s3: Objects, db: StateTable, spark: SparkSession | None = None
) -> dict[str, Any]:
    args = parse_args(argv)
    m = check_manifest(
        json.loads(
            s3.get_object(Bucket=args.artifacts_bucket, Key=args.manifest_key)["Body"].read()
        )
    )
    spark = spark or build_session(
        "ceap-recipe-lists",
        Catalog(args.catalog, args.catalog_id, args.warehouse),
        Catalog(args.personal_catalog, args.personal_catalog_id, args.warehouse),
    )
    catalog = args.personal_catalog if m["personal"] else args.catalog
    targets = f"{catalog}.{NAMESPACE}.{m['targetsTable']}"
    rejects = f"{catalog}.{NAMESPACE}.{m['rejectsTable']}"
    listed = target_rows(m, read_units(s3, args.artifacts_bucket, m["listKey"]))
    write_targets(spark, targets, spark.createDataFrame(listed, TARGETS))
    rejected = reject_rows(m, read_units(s3, args.artifacts_bucket, m.get("rejectsKey")))
    keep_from = date.fromisoformat(m["listDate"]) - timedelta(days=REJECTS_KEEP_DAYS)
    write_rejects(spark, rejects, spark.createDataFrame(rejected, REJECTS), m["runId"], keep_from)
    counts = lake_counts(spark, targets, m["runId"])
    mark_list(db, args.state_table, m, counts)
    out = {"targets": targets, "rejects": rejects, "rejected": len(rejected), **counts}
    print(json.dumps(out))
    return out
