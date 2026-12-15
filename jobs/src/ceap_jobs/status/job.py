import argparse
import json
import re
from datetime import UTC, datetime
from typing import Any

from pyspark.sql import Column, DataFrame, SparkSession, Window
from pyspark.sql import functions as sf

from ceap_jobs.rollup.job import (
    NAMESPACE,
    Plan,
    StateTable,
    c,
    check_plan,
    pinned,
    read_orders,
    write_rollup,
)
from ceap_jobs.session import Catalog, build_session

SORT_KEY = "RESULT"
SAMPLE_ROWS = 20
MASK = "(personal data)"
WAITING = ("chosen", "allowed", "deferred", "sending")
STATUS_COLUMNS = (
    "record_key",
    "quality_flags",
    "segment",
    "next_action",
    "last_asked_at",
    "campaign",
    "campaign_state",
    "risk",
    "written_at",
)
SCORE_TABLE = re.compile(r"^score_[a-z][a-z0-9_]{1,80}$")


def rfm_case() -> Column:
    r, f, m = sf.col("r"), sf.col("f"), sf.col("m")
    return (
        sf.when((r >= 4) & (f >= 4) & (m >= 4), "champions")
        .when((r >= 4) & (f <= 2), "new")
        .when((r >= 3) & (f >= 3), "loyal")
        .when((r <= 2) & (f >= 3), "at_risk")
        .when(r <= 2, "dormant")
        .otherwise("others")
    )


def read_segments(spark: SparkSession, catalog: str, plan: Plan) -> DataFrame | None:
    orders, lines = plan.get("orders"), plan.get("lines")
    if not orders or not lines or not orders.get("time"):
        return None
    times = pinned(spark, catalog, orders).select(
        c(orders["key"]).cast("string").alias("order"),
        c(orders["time"]).cast("timestamp").alias("t"),
    )
    spend = sf.lit(1.0)
    if lines.get("amount"):
        spend = c(lines["amount"]).cast("double")
    values = (
        pinned(spark, catalog, lines)
        .select(c(lines["key"]).cast("string").alias("order"), spend.alias("a"))
        .groupBy("order")
        .agg(sf.sum("a").alias("a"))
    )
    o = read_orders(spark, catalog, plan).join(times, "order").join(values, "order", "left")
    per = (
        o.where(sf.col("person").isNotNull())
        .groupBy("person")
        .agg(
            sf.countDistinct("order").alias("n"),
            sf.max("t").alias("last"),
            sf.coalesce(sf.sum("a"), sf.lit(0.0)).alias("spend"),
        )
    )
    ranked = per.select(
        "person",
        sf.ntile(5).over(Window.orderBy("last")).alias("r"),
        sf.ntile(5).over(Window.orderBy("n")).alias("f"),
        sf.ntile(5).over(Window.orderBy("spend")).alias("m"),
    )
    segments = ranked.select("person", rfm_case().alias("segment"))
    return o.select("order", "person", "done").join(segments, "person", "left")


def read_campaigns(spark: SparkSession, catalog: str, plan: Plan) -> DataFrame | None:
    programs = plan.get("programs") or []
    table = f"{catalog}.{NAMESPACE}.actions"
    if not programs or not spark.catalog.tableExists(table):
        return None
    latest = Window.partitionBy("subject").orderBy(sf.col("chosen_at").desc())
    return (
        spark.table(table)
        .where(sf.col("program").isin(programs) & ~sf.col("dry_run"))
        .select(
            sf.col("subject").alias("record_key"),
            sf.col("program").alias("campaign"),
            sf.col("status").alias("campaign_state"),
            sf.col("chosen_at"),
            sf.row_number().over(latest).alias("n"),
        )
        .where(sf.col("n") == 1)
        .select(
            "record_key", "campaign", "campaign_state", sf.col("chosen_at").alias("last_asked_at")
        )
    )


def read_reviewed(spark: SparkSession, catalog: str, plan: Plan) -> DataFrame | None:
    reviews = plan.get("reviews")
    if not reviews:
        return None
    keys = pinned(spark, catalog, reviews).select(c(reviews["key"]).cast("string").alias("order"))
    return keys.distinct().withColumn("reviewed", sf.lit(True))


def build_records(spark: SparkSession, catalog: str, plan: Plan) -> DataFrame:
    main = plan["main"]
    keys = [c(k).cast("string") for k in main["columns"]]
    marks = [sf.when(c(f["column"]).isNull(), sf.lit(f["name"])) for f in plan.get("flags", [])]
    flags = sf.filter(sf.array(*marks), lambda x: x.isNotNull()) if marks else sf.array()
    rows = pinned(spark, catalog, main).select(
        sf.concat_ws("|", *keys).alias("record_key"),
        flags.cast("array<string>").alias("quality_flags"),
    )
    rows = rows.dropDuplicates(["record_key"])
    segments = read_segments(spark, catalog, plan)
    if segments is None:
        rows = rows.withColumn("segment", sf.lit(None).cast("string")).withColumn(
            "done", sf.lit(False)
        )
    else:
        joined = segments.select(sf.col("order").alias("record_key"), "segment", "done")
        rows = rows.join(joined, "record_key", "left")
    return join_outcomes(spark, catalog, plan, rows)


def join_outcomes(spark: SparkSession, catalog: str, plan: Plan, rows: DataFrame) -> DataFrame:
    reviewed = read_reviewed(spark, catalog, plan)
    if reviewed is None:
        rows = rows.withColumn("reviewed", sf.lit(True))
    else:
        rows = rows.join(reviewed.withColumnRenamed("order", "record_key"), "record_key", "left")
    campaigns = read_campaigns(spark, catalog, plan)
    if campaigns is None:
        rows = rows.select(
            "*",
            sf.lit(None).cast("timestamp").alias("last_asked_at"),
            sf.lit(None).cast("string").alias("campaign"),
            sf.lit(None).cast("string").alias("campaign_state"),
        )
    else:
        rows = rows.join(campaigns, "record_key", "left")
    return finish_records(join_risk(spark, catalog, plan, rows))


def join_risk(spark: SparkSession, catalog: str, plan: Plan, rows: DataFrame) -> DataFrame:
    risk = plan.get("risk")
    if not risk:
        return rows.withColumn("risk", sf.lit(None).cast("double"))
    if not SCORE_TABLE.match(risk["table"]):
        raise ValueError(f"table {risk['table']!r} is not a score table")
    scores = spark.table(f"{catalog}.{NAMESPACE}.{risk['table']}").where(
        sf.col("model_version") == sf.lit(int(risk["version"]))
    )
    picked = scores.select(sf.col("entity_key").alias("record_key"), sf.col("chance").alias("risk"))
    return rows.join(picked, "record_key", "left")


def count_risk(plan: Plan, rows: DataFrame) -> dict[str, Any] | None:
    risk = plan.get("risk")
    if not risk:
        return None
    cut = float(risk["topCut"])
    got = rows.agg(
        sf.count("risk").alias("scored"), sf.sum((sf.col("risk") >= cut).cast("int")).alias("high")
    ).collect()[0]
    return {"scored": int(got["scored"]), "high": int(got["high"] or 0), "topCut": cut}


def add_risk_column(spark: SparkSession, table: str) -> None:
    if spark.catalog.tableExists(table) and "risk" not in spark.table(table).columns:
        spark.sql(f"ALTER TABLE {table} ADD COLUMNS (risk double)")


def finish_records(rows: DataFrame) -> DataFrame:
    waiting = sf.col("campaign_state").isin(*WAITING)
    unreviewed = sf.coalesce(sf.col("done"), sf.lit(False)) & ~sf.coalesce(
        sf.col("reviewed"), sf.lit(False)
    )
    next_action = (
        sf.when(waiting, "wait")
        .when(sf.size("quality_flags") > 0, "fix_data")
        .when(unreviewed, "ask_review")
        .otherwise("none")
    )
    now = sf.lit(datetime.now(UTC).replace(tzinfo=None)).cast("timestamp")
    return rows.select(
        "record_key",
        "quality_flags",
        "segment",
        next_action.alias("next_action"),
        "last_asked_at",
        "campaign",
        "campaign_state",
        "risk",
        now.alias("written_at"),
    )


def build_result(plan: Plan, rows: DataFrame, now: datetime) -> dict[str, Any]:
    counts = [
        {"nextAction": r["next_action"], "rows": int(r["count"])}
        for r in rows.groupBy("next_action").count().orderBy(sf.desc("count")).collect()
    ]
    masked = bool(plan["main"].get("masked"))
    sample = []
    for r in rows.orderBy("record_key").limit(SAMPLE_ROWS).collect():
        row = {k: "" if r[k] is None else str(r[k]) for k in STATUS_COLUMNS if k != "quality_flags"}
        row["quality_flags"] = ",".join(r["quality_flags"] or [])
        if masked:
            row["record_key"] = MASK
        sample.append(row)
    stamp = now.strftime("%Y-%m-%dT%H:%M:%SZ")
    versions = {
        t["dataset"]: int(t["version"])
        for t in (plan.get(p) for p in ("main", "lines", "orders", "people", "reviews"))
        if t
    }
    body = {
        "table": plan["table"],
        "rows": sum(x["rows"] for x in counts),
        "counts": counts,
        "sample": sample,
        "lastWritten": stamp,
        "versions": versions,
    }
    if (risk := count_risk(plan, rows)) is not None:
        body["risk"] = risk
    return {
        "pk": {"S": f"STATUS#{plan['dataset']}"},
        "sk": {"S": SORT_KEY},
        "body": {"S": json.dumps(body, sort_keys=True)},
        "at": {"S": stamp},
    }


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-status")
    parser.add_argument("--plan", type=lambda v: check_plan(json.loads(v)), required=True)
    parser.add_argument("--state_table", required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    args, _ = parser.parse_known_args(argv)
    return args


def run(argv: list[str], db: StateTable, spark: SparkSession | None = None) -> dict[str, Any]:
    args = parse_args(argv)
    plan: Plan = args.plan
    spark = spark or build_session(
        "ceap-status", Catalog(args.catalog, args.catalog_id, args.warehouse)
    )
    rows = build_records(spark, args.catalog, plan).cache()
    table = f"{args.catalog}.{NAMESPACE}.{plan['table']}"
    add_risk_column(spark, table)
    write_rollup(spark, rows, table, "record_key")
    item = build_result(plan, rows, datetime.now(UTC))
    db.put_item(TableName=args.state_table, Item=item)
    rows.unpersist()
    result: dict[str, Any] = json.loads(item["body"]["S"])
    return result
