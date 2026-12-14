import argparse
import json
from collections.abc import Collection
from dataclasses import asdict, dataclass, field
from datetime import UTC, date, datetime
from typing import Any, Protocol

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.gaps.job import check_program_id
from ceap_jobs.gaps.joins import UnknownJoinError, render_joins
from ceap_jobs.names import check_dataset_id
from ceap_jobs.session import Catalog, build_session
from ceap_jobs.train.job import format_xgboost_csv, split_by_time

ACTION_COLUMNS = ["action_id", "run_id", "gap_id", "subject", "action_time"]
EVENT_KEY = "subject"
EVENT_TIME = "event_time"


class FeatureError(Exception):
    def __init__(self, code: str, message: str) -> None:
        super().__init__(f"{code}: {message}")
        self.code = code


class ObjectWriter(Protocol):
    def put_object(self, **kwargs: Any) -> Any: ...


@dataclass(frozen=True)
class FeatureProgram:
    program: str
    dataset: str
    features_sql: str
    label: str = "success"
    dataset_label: str = ""
    pii: frozenset[str] = field(default_factory=frozenset)
    dataset_version: int = 0
    joins: dict[str, str] = field(default_factory=dict)
    join_versions: dict[str, int] = field(default_factory=dict)
    catalog: str = "s3tablescatalog"
    namespace: str = "ceap"

    def table(self, name: str) -> str:
        return f"{self.catalog}.{self.namespace}.{name}"


@dataclass(frozen=True)
class FeatureManifest:
    program: str
    cutoff: str
    rows: int
    columns: list[str]
    dataset_versions: dict[str, int]


def list_feature_columns(events: DataFrame) -> list[str]:
    numeric = ("double", "float", "int", "bigint", "smallint")
    return [n for n, t in events.dtypes if n not in (EVENT_KEY, EVENT_TIME) and t in numeric]


def join_as_of(actions: DataFrame, events: DataFrame, key: str = EVENT_KEY) -> DataFrame:
    cols = list_feature_columns(events)
    ev = events.select(
        sf.col(key).alias("_key"), sf.col(EVENT_TIME).cast("timestamp").alias("_event_time"), *cols
    )
    actions = actions.withColumn("action_time", sf.col("action_time").cast("timestamp"))
    joined = actions.join(
        ev, (actions[key] == ev["_key"]) & (ev["_event_time"] < actions["action_time"]), "left"
    )
    age = sf.max("_event_time").cast("long")
    aggs = [
        sf.count("_event_time").alias("n_events"),
        ((sf.first("action_time").cast("long") - age) / 86400.0).alias("days_since_last"),
        sf.max("_event_time").alias("last_event_time"),
        *[sf.avg(c).alias(f"avg_{c}") for c in cols],
    ]
    return joined.groupBy(*actions.columns).agg(*aggs)


def attach_labels(features: DataFrame, outcomes: DataFrame, label: str = "success") -> DataFrame:
    treated = outcomes.where((sf.col("arm") == "treated") & sf.col("final")).select(
        "run_id", "gap_id", sf.col(label).cast("int").alias("label")
    )
    return features.join(treated, ["run_id", "gap_id"], "inner")


def drop_pii(features: DataFrame, pii: Collection[str]) -> DataFrame:
    gone = {c for c in features.columns for p in pii if c in (p, f"avg_{p}")}
    return features.drop(*sorted(gone))


def read_actions(spark: SparkSession, p: FeatureProgram) -> DataFrame:
    actions = spark.table(p.table("actions")).where(
        (sf.col("program") == p.program)
        & (sf.col("arm") == "treated")
        & (sf.col("status") == "executed")
        & ~sf.col("dry_run")
    )
    return actions.select(*ACTION_COLUMNS[:4], sf.col("executed_at").alias("action_time"))


def render_features(spark: SparkSession, p: FeatureProgram, run_day: date) -> DataFrame:
    view = "features_source"
    read_version(spark, p.table(f"ds_{p.dataset}"), p.dataset_version).createOrReplaceTempView(view)
    sql = p.features_sql.replace("{{dataset}}", view).replace("{{run_day}}", run_day.isoformat())
    events = spark.sql(render_feature_joins(spark, p, sql))
    if EVENT_KEY not in events.columns or EVENT_TIME not in events.columns:
        raise FeatureError("bad_features_sql", "the features SQL needs subject and event_time")
    return events


def read_version(spark: SparkSession, table: str, version: int) -> DataFrame:
    rows = spark.table(table)
    if version > 0 and "_dataset_version" in rows.columns:
        return rows.where(sf.col("_dataset_version") == sf.lit(version))
    return rows


def parse_feature_joins(raw: dict[str, Any]) -> tuple[dict[str, str], dict[str, int]]:
    joins: dict[str, str] = {}
    versions: dict[str, int] = {}
    for name, value in raw.items():
        if isinstance(value, dict):
            joins[str(name)] = str(value["dataset"])
            versions[str(name)] = int(value.get("version", 0))
        else:
            joins[str(name)] = str(value)
    return joins, versions


def render_feature_joins(spark: SparkSession, p: FeatureProgram, sql: str) -> str:
    views = {}
    for name, dataset in p.joins.items():
        views[name] = f"features_join_{name}"
        source = p.table(f"ds_{check_dataset_id(dataset)}")
        rows = read_version(spark, source, p.join_versions.get(name, 0))
        rows.createOrReplaceTempView(views[name])
    try:
        return render_joins(sql, views)
    except UnknownJoinError as err:
        raise FeatureError("unknown_join", str(err)) from err


def build_features(spark: SparkSession, p: FeatureProgram, run_day: date) -> DataFrame:
    cutoff = sf.lit(run_day).cast("timestamp")
    events = drop_pii(render_features(spark, p, run_day), p.pii)
    if p.dataset_label and p.dataset_label in events.columns:
        return label_from_dataset(events.where(sf.col(EVENT_TIME) < cutoff), p.dataset_label)
    actions = read_actions(spark, p).where(sf.col("action_time") < cutoff)
    features = join_as_of(actions, events.where(sf.col(EVENT_TIME) < cutoff))
    labelled = attach_labels(features, spark.table(p.table("outcomes")), p.label)
    return labelled.withColumn("day", sf.to_date("action_time"))


def label_from_dataset(events: DataFrame, label: str) -> DataFrame:
    rows = events.select(
        sf.col(EVENT_KEY).alias("action_id"),
        sf.lit(None).cast("string").alias("run_id"),
        sf.col(EVENT_KEY).alias("gap_id"),
        sf.col(EVENT_TIME).alias("action_time"),
        *[sf.col(c) for c in events.columns if c != label],
        sf.col(label).cast("int").alias("label"),
    )
    return rows.withColumn("day", sf.to_date("action_time"))


def describe_output(p: FeatureProgram, features: DataFrame, run_day: date) -> FeatureManifest:
    return FeatureManifest(
        program=p.program,
        cutoff=datetime.combine(run_day, datetime.min.time(), UTC).isoformat(),
        rows=features.count(),
        columns=features.columns,
        dataset_versions={p.dataset: p.dataset_version},
    )


def write_features(
    spark: SparkSession, s3: ObjectWriter, bucket: str, p: FeatureProgram, run_day: date
) -> FeatureManifest:
    features = build_features(spark, p, run_day)
    table = p.table(f"features_{p.program.replace('-', '_')}")
    features.writeTo(table).partitionedBy(sf.months("day")).createOrReplace()
    manifest = describe_output(p, features, run_day)
    prefix = f"features/{p.program}/{run_day.isoformat()}"
    export_training_csv(s3, bucket, prefix, features)
    s3.put_object(
        Bucket=bucket, Key=f"{prefix}/manifest.json", Body=json.dumps(asdict(manifest)).encode()
    )
    return manifest


def export_training_csv(s3: ObjectWriter, bucket: str, prefix: str, features: DataFrame) -> None:
    rows = [r.asDict() for r in features.collect()]
    train, validation = split_by_time(rows)
    validation = sorted(validation, key=lambda r: str(r["gap_id"]))
    columns = [c for c in features.columns if c == "n_events" or c.startswith(("avg_", "days_"))]
    for name, part in (("train", train), ("validation", validation)):
        body = format_xgboost_csv(part, columns).encode()
        s3.put_object(Bucket=bucket, Key=f"{prefix}/{name}.csv", Body=body)


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-features")
    parser.add_argument("--program", type=check_program_id, required=True)
    parser.add_argument("--dataset", required=True)
    parser.add_argument("--dataset_version", type=int, default=0)
    parser.add_argument("--features_sql", required=True)
    parser.add_argument("--pii", default="")
    parser.add_argument("--joins", type=json.loads, default={})
    parser.add_argument("--label", default="")
    parser.add_argument("--run_day", type=date.fromisoformat, default=datetime.now(UTC).date())
    parser.add_argument("--artifacts_bucket", required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    args, _ = parser.parse_known_args(argv)
    return args


def run(argv: list[str], s3: ObjectWriter) -> FeatureManifest:
    args = parse_args(argv)
    spark = build_session("ceap-features", Catalog(args.catalog, args.catalog_id, args.warehouse))
    joins, versions = parse_feature_joins(args.joins)
    p = FeatureProgram(
        program=args.program,
        dataset=args.dataset,
        features_sql=args.features_sql,
        pii=frozenset(c for c in args.pii.split(",") if c),
        dataset_label=args.label,
        dataset_version=args.dataset_version,
        joins=joins,
        join_versions=versions,
        catalog=args.catalog,
    )
    return write_features(spark, s3, args.artifacts_bucket, p, args.run_day)
