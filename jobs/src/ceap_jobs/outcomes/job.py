import argparse
import json
import logging
from collections.abc import Callable
from dataclasses import dataclass
from datetime import UTC, date, datetime, timedelta
from typing import Any, Protocol

import yaml
from pyspark.sql import Column, DataFrame, SparkSession, Window
from pyspark.sql import functions as sf

from ceap_jobs.gaps.job import check_program_id
from ceap_jobs.logs import configure_logging
from ceap_jobs.names import check_dataset_id
from ceap_jobs.session import Catalog, build_session

NAMESPACE = "ceap"
ANSWER_DAYS = 14
DESCRIPTION_DAYS = 7
FIX_DAYS = 14
JOB_STATE_KIND = "job_state"
JOB_SUCCEEDED = "SUCCEEDED"
ROUTE_KIND = "route"
HAND_OFF_KIND = "hand_off"
RECEIPT_SENT = "sent"
OUTCOME_DAYS = 30
LIVE_DAYS = 30
ANSWER_KIND = "ask"
FILL_KIND = "auto_fill"
REPLAY_SOURCE = "replay"
KEY = ["run_id", "gap_id"]
OUTCOME_COLUMNS = [
    "run_id",
    "program",
    "program_version",
    "run_day",
    "gap_id",
    "subject",
    "arm",
    "kind",
    "status",
    "success",
    "final",
    "replayed",
    "closed_by",
    "time_to_fix_hours",
    "window_end",
    "measured_at",
    "amount",
    "fraud_confirmed",
]
HOLD_KIND = "hold"
PAYMENT_KEY = (
    "concat_ws('-', CAST(step AS STRING), name_orig, "
    "CAST(CAST(round(amount * 100) AS BIGINT) AS STRING))"
)

log = logging.getLogger("ceap.outcomes")


class OutcomeError(Exception):
    def __init__(self, code: str, message: str) -> None:
        super().__init__(f"{code}: {message}")
        self.code = code


class ItemQuerier(Protocol):
    def query(self, **kwargs: Any) -> Any: ...


@dataclass(frozen=True)
class OutcomeProgram:
    program: str
    success: str
    dataset: str = ""
    subject: str = ""
    field: str = "description"
    catalog: str = "s3tablescatalog"
    outcome_sql: str = ""
    window_days: int = OUTCOME_DAYS
    joins: tuple[str, ...] = ()

    def table(self, name: str) -> str:
        return f"{self.catalog}.{NAMESPACE}.{name}"


def join_live(gaps: DataFrame, actions: DataFrame) -> DataFrame:
    latest = Window.partitionBy(*KEY).orderBy(
        sf.col("executed_at").desc_nulls_last(), sf.col("chosen_at").desc()
    )
    live = (
        actions.where(~sf.col("dry_run"))
        .withColumn("_n", sf.row_number().over(latest))
        .where(sf.col("_n") == 1)
        .select(*KEY, "arm", "kind", "status", "executed_at")
    )
    found = gaps.select(*KEY, "program", "program_version", "run_day", "subject")
    start = sf.coalesce(sf.to_date("executed_at"), sf.col("run_day"))
    return found.join(live, KEY).withColumn("start_day", start)


def score_hits(base: DataFrame, hits: DataFrame, days: int, as_of: date) -> DataFrame:
    scored = base.withColumn("window_end", sf.date_add("start_day", days))
    day = sf.to_date("captured_at")
    inside = (
        (day >= sf.col("start_day"))
        & (day <= sf.col("window_end"))
        & (day <= sf.lit(as_of).cast("date"))
    )
    first = Window.partitionBy(*KEY).orderBy("rank", "captured_at")
    every = Window.partitionBy(*KEY)
    matched = (
        scored.select(*KEY, "start_day", "window_end")
        .join(hits, "gap_id")
        .where(inside)
        .withColumn("_n", sf.row_number().over(first))
        .withColumn("_replayed", sf.max(sf.col("source") == REPLAY_SOURCE).over(every))
        .where(sf.col("_n") == 1)
        .select(
            *KEY,
            "closed_by",
            "_replayed",
            sf.lit(True).alias("_hit"),
            sf.col("captured_at").alias("_closed_at"),
        )
    )
    return finish_outcomes(scored.join(matched, KEY, "left"), as_of)


def pick_optional(rows: DataFrame, name: str, kind: str) -> Column:
    value = sf.col(name) if name in rows.columns else sf.lit(None)
    return value.cast(kind).alias(name)


def measure_hours(rows: DataFrame) -> Column:
    if "_closed_at" not in rows.columns:
        return sf.lit(None).cast("double").alias("time_to_fix_hours")
    start = sf.coalesce(sf.col("executed_at"), sf.col("run_day").cast("timestamp"))
    seconds = sf.unix_timestamp("_closed_at") - sf.unix_timestamp(start)
    return (seconds / 3600).cast("double").alias("time_to_fix_hours")


def finish_outcomes(rows: DataFrame, as_of: date) -> DataFrame:
    measured = sf.lit(datetime.now(UTC).replace(tzinfo=None)).cast("timestamp")
    return rows.select(
        *KEY[:1],
        "program",
        sf.col("program_version").cast("int").alias("program_version"),
        "run_day",
        "gap_id",
        "subject",
        sf.coalesce(sf.col("arm"), sf.lit("treated")).alias("arm"),
        "kind",
        "status",
        sf.col("_hit").isNotNull().alias("success"),
        (sf.col("window_end") <= sf.lit(as_of).cast("date")).alias("final"),
        sf.coalesce(sf.col("_replayed"), sf.lit(False)).alias("replayed"),
        sf.col("closed_by").cast("string").alias("closed_by"),
        measure_hours(rows),
        "window_end",
        measured.alias("measured_at"),
        pick_optional(rows, "amount", "double"),
        pick_optional(rows, "fraud_confirmed", "boolean"),
    )


def pick_results(results: DataFrame, kind: str, closed_by: Column, rank: int) -> DataFrame:
    return results.where(sf.col("kind") == kind).select(
        "gap_id", "captured_at", "source", closed_by.alias("closed_by"), sf.lit(rank).alias("rank")
    )


def measure_answered(
    gaps: DataFrame, actions: DataFrame, results: DataFrame, as_of: date
) -> DataFrame:
    hits = pick_results(results, ANSWER_KIND, sf.lit(None).cast("string"), 1)
    return score_hits(join_live(gaps, actions), hits, ANSWER_DAYS, as_of)


def measure_outcome_query(
    gaps: DataFrame,
    actions: DataFrame,
    results: DataFrame,
    answers: DataFrame,
    days: int,
    as_of: date,
) -> DataFrame:
    sent = (
        results.where((sf.col("kind") == HAND_OFF_KIND) & (sf.col("value") == RECEIPT_SENT))
        .select("gap_id")
        .distinct()
        .withColumn("_sent", sf.lit(True))
    )
    base = join_live(gaps, actions).join(sent, "gap_id", "left")
    measured = base.where((sf.col("arm") == "holdout") | sf.col("_sent").isNotNull())
    found = answers.select(
        sf.col("subject").cast("string").alias("subject"),
        sf.col("succeeded").cast("boolean").alias("_succeeded"),
        pick_optional(answers, "value", "double").alias("amount"),
    )
    rows = (
        measured.withColumn("window_end", sf.date_add("start_day", days))
        .join(found, "subject", "left")
        .withColumn("_hit", sf.when(sf.col("_succeeded"), sf.lit(True)))
        .withColumn("_replayed", sf.lit(False))
        .withColumn("closed_by", sf.lit(None).cast("string"))
    )
    return finish_outcomes(rows, as_of)


def measure_description(
    gaps: DataFrame, actions: DataFrame, results: DataFrame, snapshot: DataFrame, as_of: date
) -> DataFrame:
    base = join_live(gaps, actions)
    organic = (
        base.select("gap_id", "subject", "run_day")
        .join(snapshot, "subject")
        .where(sf.col("seen_on") > sf.col("run_day"))
        .select(
            "gap_id",
            sf.col("seen_on").cast("timestamp").alias("captured_at"),
            sf.lit("dataset").alias("source"),
            sf.lit("organic").alias("closed_by"),
            sf.lit(3).alias("rank"),
        )
    )
    hits = (
        pick_results(results, FILL_KIND, sf.lit("fill"), 1)
        .unionByName(pick_results(results, ANSWER_KIND, sf.lit("answer"), 2))
        .unionByName(organic)
    )
    return score_hits(base, hits, DESCRIPTION_DAYS, as_of)


def measure_loss(
    gaps: DataFrame, actions: DataFrame, payments: DataFrame, as_of: date
) -> DataFrame:
    base = join_live(gaps, actions).join(payments.dropDuplicates(["subject"]), "subject", "left")
    rows = base.select(
        "*",
        sf.col("start_day").alias("window_end"),
        sf.when(sf.col("kind") == HOLD_KIND, sf.lit(True)).alias("_hit"),
        sf.lit(None).cast("string").alias("closed_by"),
        sf.lit(False).alias("_replayed"),
    )
    return finish_outcomes(rows, as_of)


def find_closed_days(gaps: DataFrame, base: DataFrame) -> DataFrame:
    days = gaps.select(sf.col("run_day").alias("later_day")).distinct()
    seen = gaps.select("subject", sf.col("run_day").alias("later_day")).distinct()
    later = base.select("gap_id", "subject", "run_day").join(
        days, sf.col("later_day") > sf.col("run_day")
    )
    return later.join(seen, ["subject", "later_day"], "left_anti").select(
        "gap_id",
        sf.col("later_day").cast("timestamp").alias("captured_at"),
        sf.lit("gaps").alias("source"),
        sf.lit(None).cast("string").alias("closed_by"),
        sf.lit(2).alias("rank"),
    )


def measure_time_to_fix(
    gaps: DataFrame, actions: DataFrame, results: DataFrame, as_of: date
) -> DataFrame:
    base = join_live(gaps, actions)
    succeeded = results.where(sf.col("value") == JOB_SUCCEEDED)
    hits = pick_results(succeeded, JOB_STATE_KIND, sf.lit("fix"), 1).unionByName(
        find_closed_days(gaps, base)
    )
    scored = score_hits(base, hits, FIX_DAYS, as_of)
    by_kind = sf.when(sf.col("kind") == ROUTE_KIND, sf.lit(ROUTE_KIND)).otherwise(sf.lit("none"))
    closed = sf.when(sf.col("success"), sf.coalesce(sf.col("closed_by"), by_kind))
    return scored.withColumn("closed_by", closed.cast("string"))


def read_time_to_fix(spark: SparkSession, p: OutcomeProgram, as_of: date) -> DataFrame:
    gaps, actions, results = read_sources(spark, p)
    return measure_time_to_fix(gaps, actions, results, as_of)


def read_loss(spark: SparkSession, p: OutcomeProgram, as_of: date) -> DataFrame:
    gaps, actions, _ = read_sources(spark, p)
    payments = spark.table(p.table(f"ds_{check_dataset_id(p.dataset)}")).select(
        sf.expr(PAYMENT_KEY).alias("subject"),
        sf.col("amount").cast("double").alias("amount"),
        (sf.col("is_fraud").cast("int") == 1).alias("fraud_confirmed"),
    )
    return measure_loss(gaps, actions, payments, as_of)


def read_answered(spark: SparkSession, p: OutcomeProgram, as_of: date) -> DataFrame:
    gaps, actions, results = read_sources(spark, p)
    return measure_answered(gaps, actions, results, as_of)


def read_outcome_query(spark: SparkSession, p: OutcomeProgram, as_of: date) -> DataFrame:
    if not p.outcome_sql.strip():
        raise OutcomeError("outcome_query_missing", "success outcome_query needs outcome.sql")
    gaps, actions, results = read_sources(spark, p)
    table = p.table(f"ds_{check_dataset_id(p.dataset)}")
    answers = spark.sql(p.outcome_sql.replace("{{dataset}}", table))
    return measure_outcome_query(gaps, actions, results, answers, p.window_days, as_of)


def read_description(spark: SparkSession, p: OutcomeProgram, as_of: date) -> DataFrame:
    gaps, actions, results = read_sources(spark, p)
    snapshot = (
        spark.table(p.table(f"ds_{check_dataset_id(p.dataset)}"))
        .where(sf.col(f"`{p.field}`").isNotNull())
        .select(
            sf.col(f"`{p.subject}`").cast("string").alias("subject"),
            sf.col("_ingest_day").cast("date").alias("seen_on"),
        )
    )
    return measure_description(gaps, actions, results, snapshot, as_of)


def read_sources(spark: SparkSession, p: OutcomeProgram) -> tuple[DataFrame, DataFrame, DataFrame]:
    mine = sf.col("program") == p.program
    return (
        spark.table(p.table("gaps")).where(mine),
        spark.table(p.table("actions")).where(mine),
        spark.table(p.table("results")).where(mine),
    )


METRICS: dict[str, Callable[[SparkSession, OutcomeProgram, date], DataFrame]] = {
    "answered": read_answered,
    "description_present_and_correct": read_description,
    "loss_vs_holdout": read_loss,
    "time_to_fix": read_time_to_fix,
    "outcome_query": read_outcome_query,
}


def measure_outcomes(spark: SparkSession, program: OutcomeProgram, as_of: date) -> DataFrame:
    measure = METRICS.get(program.success)
    if measure is None:
        raise OutcomeError("metric_not_supported", f"metric {program.success} has no measure")
    return measure(spark, program, as_of)


def write_outcomes(spark: SparkSession, outcomes: DataFrame, table: str) -> int:
    rows = outcomes.select(*OUTCOME_COLUMNS)
    if not spark.catalog.tableExists(table):
        rows.limit(0).writeTo(table).using("iceberg").partitionedBy(
            sf.col("program"), sf.col("run_day")
        ).create()
    rows.createOrReplaceTempView("new_outcomes")
    spark.sql(
        f"MERGE INTO {table} t USING new_outcomes s "
        "ON t.run_id = s.run_id AND t.gap_id = s.gap_id "
        "WHEN MATCHED AND (s.final OR NOT t.final) THEN UPDATE SET * "
        "WHEN NOT MATCHED THEN INSERT *"
    )
    return rows.count()


def read_program(db: ItemQuerier, table: str, program: str, catalog: str) -> OutcomeProgram:
    out = db.query(
        TableName=table,
        KeyConditionExpression="pk = :pk AND begins_with(sk, :v)",
        ExpressionAttributeValues={":pk": {"S": f"PROGRAM#{program}"}, ":v": {"S": "VERSION#"}},
        ScanIndexForward=False,
        Limit=1,
    )
    items = out.get("Items") or []
    if not items:
        raise OutcomeError("program_not_found", f"program {program} does not exist")
    spec = yaml.safe_load(items[0]["specYaml"]["S"]) or {}
    outcome = spec.get("outcome") or {}
    return OutcomeProgram(
        outcome_sql=str(outcome.get("sql", "")),
        window_days=int(outcome.get("window_days", OUTCOME_DAYS)),
        program=program,
        success=str(spec.get("success", "")),
        dataset=str(spec.get("dataset", "")),
        subject=str(spec.get("subject", "")),
        catalog=catalog,
        joins=tuple(str(d) for d in (spec.get("joins") or {}).values()),
    )


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-outcomes")
    parser.add_argument("--program", type=check_program_id)
    parser.add_argument("--as_of", type=date.fromisoformat, default=datetime.now(UTC).date())
    parser.add_argument("--state_table", required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    args, _ = parser.parse_known_args(argv)
    return args


def select_programs(actions: DataFrame, as_of: date, days: int = LIVE_DAYS) -> list[str]:
    since = sf.lit(as_of - timedelta(days=days)).cast("date")
    live = actions.where(~sf.col("dry_run") & (sf.to_date("chosen_at") >= since))
    return [r["program"] for r in live.select("program").distinct().orderBy("program").collect()]


def pick_programs(spark: SparkSession, args: argparse.Namespace) -> list[str]:
    if args.program:
        return [args.program]
    return select_programs(spark.table(f"{args.catalog}.{NAMESPACE}.actions"), args.as_of)


def measure_program(
    spark: SparkSession, db: ItemQuerier, args: argparse.Namespace, pid: str
) -> int:
    program = read_program(db, args.state_table, pid, args.catalog)
    if program.success not in METRICS:
        log.warning(json.dumps({"event": "metric_not_supported", "metric": program.success}))
        return 0
    outcomes = measure_outcomes(spark, program, args.as_of)
    return write_outcomes(spark, outcomes, program.table("outcomes"))


def run(argv: list[str], db: ItemQuerier) -> int:
    args = parse_args(argv)
    configure_logging()
    spark = build_session("ceap-outcomes", Catalog(args.catalog, args.catalog_id, args.warehouse))
    return sum(measure_program(spark, db, args, pid) for pid in pick_programs(spark, args))
