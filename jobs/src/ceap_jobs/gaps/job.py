import argparse
import hashlib
import json
import re
from dataclasses import dataclass
from datetime import UTC, date, datetime, timedelta
from typing import Any, Protocol

import yaml
from py4j.protocol import Py4JJavaError  # type: ignore[import-untyped]
from pyspark.errors import AnalysisException, ParseException, PySparkException
from pyspark.sql import Column, DataFrame, SparkSession
from pyspark.sql import functions as sf
from pyspark.sql.window import Window

from ceap_jobs.gaps.joins import (
    JoinRead,
    StateTable,
    UnknownJoinError,
    find_relations,
    parse_joins,
    render_joins,
    snapshot_view,
    write_relations,
)
from ceap_jobs.logs import configure_logging
from ceap_jobs.names import check_dataset_id
from ceap_jobs.session import Catalog, build_session

GAP_ID_LENGTH = 16
GAP_ID_SEPARATOR = "\n"
REQUIRED_COLUMNS = ("subject", "field")
NAMESPACE = "ceap"
RUN_ID = re.compile(r"^[0-9A-HJKMNP-TV-Z]{26}$")
PROGRAM_ID = re.compile(r"^[a-z][a-z0-9-]{2,39}$")
GAP_COLUMNS = ["gap_id", "subject", "field", "detail", "eligible", "excluded_reason"]
SCORE_COLUMNS = ["score", "model_version"]
ONLINE_VIEW = "online_decisions"
ONLINE_RUN_PREFIX = "online-"


class GapError(Exception):
    def __init__(self, code: str, message: str) -> None:
        super().__init__(f"{code}: {message}")
        self.code = code


def render_gap_sql(
    sql: str, snapshot_view: str, run_day: date, decisions_view: str = ONLINE_VIEW
) -> str:
    out = sql.replace("{{dataset}}", snapshot_view).replace("{{run_day}}", run_day.isoformat())
    return out.replace("{{online_decisions}}", decisions_view)


def publish_online_decisions(spark: SparkSession, table: str, program: str) -> str:
    rows = spark.createDataFrame([], "subject string")
    if spark.catalog.tableExists(table) and "run_id" in spark.table(table).columns:
        online = spark.table(table).where(
            (sf.col("program") == program) & sf.col("run_id").startswith(ONLINE_RUN_PREFIX)
        )
        rows = online.select(sf.col("subject").cast("string").alias("subject"))
    rows.createOrReplaceTempView(ONLINE_VIEW)
    return ONLINE_VIEW


def snapshot_dataset(spark: SparkSession, dataset: str, version: int, run_day: date) -> str:
    view = "snapshot_" + dataset.rsplit(".", 1)[-1]
    rows = spark.table(dataset).where(
        (sf.col("_dataset_version") == sf.lit(version))
        & (sf.col("_ingest_day") <= sf.lit(run_day).cast("date"))
    )
    rows.createOrReplaceTempView(view)
    return view


def compute_gap_id(program: str, subject: str, field: str) -> str:
    text = GAP_ID_SEPARATOR.join([program, subject, field])
    return hashlib.sha256(text.encode("utf-8")).hexdigest()[:GAP_ID_LENGTH]


def build_gap_id(program: str) -> Column:
    joined = sf.concat_ws(GAP_ID_SEPARATOR, sf.lit(program), sf.col("subject"), sf.col("field"))
    return sf.substring(sf.sha2(joined, 256), 1, GAP_ID_LENGTH)


def read_first_line(err: Exception) -> str:
    lines = [line.strip() for line in str(err).splitlines() if line.strip()]
    return lines[0] if lines else type(err).__name__


def run_gap_sql(spark: SparkSession, sql: str) -> DataFrame:
    try:
        df = spark.sql(sql)
    except (AnalysisException, ParseException) as err:
        raise GapError("gap_sql_error", read_first_line(err)) from err
    return df


def check_gap_output(df: DataFrame, exclude: list[str]) -> None:
    types = dict(df.dtypes)
    for name in REQUIRED_COLUMNS:
        if name not in types:
            raise GapError("bad_gap_output", f"the SQL output has no {name} column")
    for name in exclude:
        if types.get(name) != "boolean":
            raise GapError("bad_gap_output", f"the exclude column {name} must be a boolean")


def find_gaps(spark: SparkSession, sql: str, program: str, exclude: list[str]) -> DataFrame:
    raw = run_gap_sql(spark, sql)
    check_gap_output(raw, exclude)
    detail = sf.col("detail").cast("string") if "detail" in raw.columns else sf.lit(None)
    flags = [sf.coalesce(sf.col(f"`{name}`"), sf.lit(False)).alias(name) for name in exclude]
    rows = raw.select(
        sf.col("subject").cast("string").alias("subject"),
        sf.col("field").cast("string").alias("field"),
        detail.cast("string").alias("detail"),
        *flags,
    ).where(sf.col("subject").isNotNull() & sf.col("field").isNotNull())
    rows = rows.withColumn("gap_id", build_gap_id(program))
    kept = sf.min(sf.struct("detail", "subject", "field", *exclude)).alias("row")
    return rows.groupBy("gap_id").agg(kept).select("gap_id", "row.*")


@dataclass(frozen=True)
class RunMeta:
    run_id: str
    program: str
    program_version: int
    run_day: date
    mode: str = "dry_run"


@dataclass(frozen=True)
class GapSummary:
    gaps: int
    subjects: int
    eligible_gaps: int
    eligible_subjects: int


@dataclass(frozen=True)
class StoredProgram:
    dataset: str
    exclude: list[str]
    cooldown_days: int
    sql: str


class EventSender(Protocol):
    def put_events(self, **kwargs: Any) -> Any: ...


def find_reason(exclude: list[str]) -> Column:
    reason: Column = sf.lit(None).cast("string")
    for name in reversed(exclude):
        reason = sf.when(sf.col(f"`{name}`"), sf.lit(f"exclude:{name}")).otherwise(reason)
    return reason


def find_recent_subjects(actions: DataFrame, cooldown_days: int, run_day: date) -> DataFrame:
    since = run_day - timedelta(days=cooldown_days)
    day = sf.to_date(sf.col("executed_at"))
    return (
        actions.where(~sf.col("dry_run") & (sf.col("status") == "executed"))
        .where((day >= sf.lit(since)) & (day <= sf.lit(run_day)))
        .select(sf.col("subject").alias("recent_subject"))
        .distinct()
    )


def apply_eligibility(
    gaps: DataFrame,
    exclude: list[str],
    cooldown_days: int,
    actions: DataFrame | None,
    run_day: date,
) -> DataFrame:
    reason = find_reason(exclude)
    if cooldown_days > 0 and actions is not None:
        recent = find_recent_subjects(actions, cooldown_days, run_day)
        gaps = gaps.join(recent, gaps["subject"] == recent["recent_subject"], "left")
        cooled = sf.col("recent_subject").isNotNull()
        reason = sf.coalesce(reason, sf.when(cooled, sf.lit("cooldown")))
    marked = gaps.withColumn("excluded_reason", reason)
    return marked.withColumn("eligible", sf.col("excluded_reason").isNull()).select(*GAP_COLUMNS)


def summarize_gaps(gaps: DataFrame) -> GapSummary:
    eligible_subject = sf.when(sf.col("eligible"), sf.col("subject"))
    row = gaps.agg(
        sf.count(sf.lit(1)).alias("gaps"),
        sf.countDistinct("subject").alias("subjects"),
        sf.sum(sf.col("eligible").cast("long")).alias("eligible_gaps"),
        sf.countDistinct(eligible_subject).alias("eligible_subjects"),
    ).first()
    values = row.asDict() if row else {}
    return GapSummary(*(int(values.get(k) or 0) for k in GapSummary.__dataclass_fields__))


def write_gaps(gaps: DataFrame, table: str, meta: RunMeta) -> GapSummary:
    if not RUN_ID.match(meta.run_id):
        raise ValueError(f"run id {meta.run_id!r} is not a ULID")
    spark = gaps.sparkSession
    rows = gaps.select(
        sf.lit(meta.run_id).alias("run_id"),
        sf.lit(meta.program).alias("program"),
        sf.lit(meta.program_version).cast("int").alias("program_version"),
        sf.lit(meta.run_day).cast("date").alias("run_day"),
        *GAP_COLUMNS,
        *SCORE_COLUMNS,
        sf.lit(datetime.now(UTC).replace(tzinfo=None)).cast("timestamp").alias("found_at"),
    )
    if not spark.catalog.tableExists(table):
        rows.limit(0).writeTo(table).using("iceberg").partitionedBy(
            sf.col("program"), sf.col("run_day")
        ).create()
    spark.sql(f"DELETE FROM {table} WHERE run_id = '{meta.run_id}'")
    rows.writeTo(table).append()
    return summarize_gaps(spark.table(table).where(sf.col("run_id") == meta.run_id))


def emit_gaps_found(events: EventSender, bus: str, meta: RunMeta, summary: GapSummary) -> None:
    detail = {
        "runId": meta.run_id,
        "programId": meta.program,
        "programVersion": meta.program_version,
        "mode": meta.mode,
        "runDay": meta.run_day.isoformat(),
        "gaps": summary.gaps,
        "subjects": summary.subjects,
        "eligibleGaps": summary.eligible_gaps,
        "eligibleSubjects": summary.eligible_subjects,
    }
    entry = {"Source": "ceap", "DetailType": "GapsFound", "EventBusName": bus}
    out = events.put_events(Entries=[entry | {"Detail": json.dumps(detail)}])
    if out.get("FailedEntryCount"):
        raise GapError("event_failed", f"GapsFound was not sent: {out.get('Entries')}")


def read_program(db: StateTable, table: str, program: str, version: int) -> StoredProgram:
    key = {"pk": {"S": f"PROGRAM#{program}"}, "sk": {"S": f"VERSION#{version:06d}"}}
    item = db.get_item(TableName=table, Key=key, ConsistentRead=True).get("Item")
    if not item:
        raise GapError("program_not_found", f"program {program} version {version} does not exist")
    spec = yaml.safe_load(item["specYaml"]["S"]) or {}
    rules = spec.get("eligibility") or {}
    return StoredProgram(
        dataset=check_dataset_id(item["datasetId"]["S"]),
        exclude=[str(name) for name in rules.get("exclude") or []],
        cooldown_days=int(rules.get("cooldown_days") or 0),
        sql=item["gapsSql"]["S"],
    )


def check_program_id(value: str) -> str:
    if not PROGRAM_ID.match(value):
        raise ValueError(f"program id {value!r} must match {PROGRAM_ID.pattern}")
    return value


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-gaps")
    parser.add_argument("--run_id", required=True)
    parser.add_argument("--program", type=check_program_id, required=True)
    parser.add_argument("--version", type=int, required=True)
    parser.add_argument("--dataset_version", type=int, required=True)
    parser.add_argument("--run_day", type=date.fromisoformat, required=True)
    parser.add_argument("--mode", default="dry_run")
    parser.add_argument("--joins", type=parse_joins, default=[])
    parser.add_argument("--state_table", required=True)
    parser.add_argument("--bus_name", required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    args, _ = parser.parse_known_args(argv)
    return args


def read_actions(spark: SparkSession, table: str, program: str) -> DataFrame | None:
    if not spark.catalog.tableExists(table):
        return None
    return spark.table(table).where(sf.col("program") == program)


def attach_scores(gaps: DataFrame, scores: DataFrame | None) -> DataFrame:
    if scores is None:
        return gaps.select(
            "*",
            sf.lit(None).cast("double").alias("score"),
            sf.lit(None).cast("int").alias("model_version"),
        )
    newest = Window.partitionBy("subject").orderBy(sf.col("scored_at").desc())
    latest = (
        scores.withColumn("_n", sf.row_number().over(newest))
        .where(sf.col("_n") == 1)
        .select(
            sf.col("subject").alias("_scored"),
            sf.col("score").cast("double").alias("score"),
            sf.col("model_version").cast("int").alias("model_version"),
        )
    )
    joined = gaps.join(latest, gaps["subject"] == latest["_scored"], "left")
    return joined.select(*GAP_COLUMNS, *SCORE_COLUMNS)


def read_scores(spark: SparkSession, catalog: str, program: str) -> DataFrame | None:
    table = f"{catalog}.{NAMESPACE}.scores_{program.replace('-', '_')}"
    return spark.table(table) if spark.catalog.tableExists(table) else None


def find_eligible_gaps(
    spark: SparkSession, args: argparse.Namespace, stored: StoredProgram
) -> DataFrame:
    source = f"{args.catalog}.{NAMESPACE}.ds_{stored.dataset}"
    view = snapshot_dataset(spark, source, args.dataset_version, args.run_day)
    actions_table = f"{args.catalog}.{NAMESPACE}.actions"
    decisions = publish_online_decisions(spark, actions_table, args.program)
    views = snapshot_joins(spark, args.catalog, args.joins, args.run_day)
    sql = render_with_joins(render_gap_sql(stored.sql, view, args.run_day, decisions), views)
    gaps = find_gaps(spark, sql, args.program, stored.exclude)
    actions = None
    if stored.cooldown_days > 0:
        actions = read_actions(spark, actions_table, args.program)
    eligible = apply_eligibility(gaps, stored.exclude, stored.cooldown_days, actions, args.run_day)
    return attach_scores(eligible, read_scores(spark, args.catalog, args.program))


def snapshot_joins(
    spark: SparkSession, catalog: str, joins: list[JoinRead], run_day: date
) -> dict[str, str]:
    views = {}
    for j in joins:
        source = f"{catalog}.{NAMESPACE}.ds_{j.dataset}"
        views[j.name] = snapshot_view(spark, source, j, run_day)
    return views


def render_with_joins(sql: str, views: dict[str, str]) -> str:
    try:
        return render_joins(sql, views)
    except UnknownJoinError as err:
        raise GapError("unknown_join", str(err)) from err


def check_relations(
    spark: SparkSession, db: StateTable, args: argparse.Namespace, stored: StoredProgram
) -> None:
    if not args.joins:
        return
    base = JoinRead("dataset", stored.dataset, args.dataset_version)
    relations = find_relations(spark, db, args.state_table, base, args.joins)
    write_relations(db, args.state_table, base, relations)


def run(argv: list[str], db: StateTable, events: EventSender) -> GapSummary:
    args = parse_args(argv)
    configure_logging(args.run_id).info(
        "gap run started", extra={"fields": {"program": args.program}}
    )
    meta = RunMeta(args.run_id, args.program, args.version, args.run_day, args.mode)
    stored = read_program(db, args.state_table, args.program, args.version)
    spark = build_session("ceap-gaps", Catalog(args.catalog, args.catalog_id, args.warehouse))
    try:
        gaps = find_eligible_gaps(spark, args, stored)
        summary = write_gaps(gaps, f"{args.catalog}.{NAMESPACE}.gaps", meta)
        check_relations(spark, db, args, stored)
    except (Py4JJavaError, PySparkException) as err:
        raise GapError("gap_sql_error", read_first_line(err)) from err
    emit_gaps_found(events, args.bus_name, meta, summary)
    return summary
