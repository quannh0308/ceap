import argparse
import json
from dataclasses import dataclass
from datetime import UTC, datetime, timedelta
from typing import Any

import pandas as pd
from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.find.anomaly.entities import Scored, label_shares, score_entities
from ceap_jobs.find.anomaly.series import (
    FALLS,
    RECALL_BAR,
    RESULT_SCHEMA,
    Scan,
    keep_budget,
    pick_entities,
    plan_spikes,
    scan_group,
    series_name,
    spike_recall,
    summarize,
)
from ceap_jobs.find.common import (
    BODIES,
    NAMESPACE,
    VERSION,
    Judge,
    Run,
    StateTable,
    open_session,
    parse_run,
    profiles_table,
    read_grain,
    read_profiles,
    record_run,
    spark_schema,
    write_finder,
)

FINDER = "anomalies"
GRAINS = (
    ("place_hour_day", "place", "place"),
    ("hour_level", "kind", "level"),
    ("element_day", "kind", "element"),
    ("day", "", ""),
)
MEAN_GRAINS = ("element_day",)
EPOCH = datetime(1970, 1, 1, tzinfo=UTC)
NOTHING = "No unusual days or entities: this data has no time column and no entity profiles."
RECALL = "spike_recall"
RATIO = "label_ratio"
NONE = "-"


@dataclass(frozen=True)
class Series:
    grain: str
    kind: str
    points: DataFrame


@dataclass(frozen=True)
class Found:
    rows: list[dict[str, Any]]
    judge: Judge | None


def parse_labels(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-anomalies-labels")
    parser.add_argument("--entity_column", default="")
    parser.add_argument("--label_column", default="")
    parser.add_argument("--label_value", default="")
    args, _ = parser.parse_known_args(argv)
    for name in ("entity_column", "label_column", "label_value"):
        if getattr(args, name) == NONE:
            setattr(args, name, "")
    return args


def cube_exists(spark: SparkSession, run: Run) -> bool:
    return bool(spark.catalog.tableExists(f"{run.catalog}.{NAMESPACE}.ds_{run.dataset}__cube"))


def grain_points(df: DataFrame, entity: str, mean: bool = False) -> DataFrame:
    """grain_points is one value per entity, hour and day: its rows, or a reading's day mean."""
    key = sf.col(entity).cast("string") if entity else sf.lit("")
    hour = sf.col("hour") if entity else sf.lit(-1)
    picked = df.where(sf.col("day").isNotNull() & (sf.col("day") != ""))
    value = sf.col("rows").cast("double")
    mean = mean and {"sums", "counts"} <= set(df.columns)
    if mean:
        value = sf.aggregate(sf.map_values("sums"), sf.lit(0.0), lambda a, b: a + b) / sf.aggregate(
            sf.map_values("counts"), sf.lit(0).cast("long"), lambda a, b: a + b
        )
    picked = picked.select(
        sf.coalesce(key, sf.lit("")).alias("entity"),
        sf.coalesce(hour, sf.lit(-1)).cast("int").alias("hour"),
        sf.col("day"),
        value.alias("value"),
        sf.col("rows").cast("double").alias("weight"),
    )
    agg = sf.avg("value") if mean else sf.sum("value")
    return picked.groupBy("entity", "hour", "day").agg(
        agg.alias("value"), sf.sum("weight").alias("weight")
    )


def read_series(spark: SparkSession, run: Run) -> Series | None:
    if not cube_exists(spark, run):
        return None
    for grain, entity, kind in GRAINS:
        points = grain_points(read_grain(spark, run, grain), entity, grain in MEAN_GRAINS).cache()
        if points.limit(1).count():
            return Series(grain, kind, points)
        points.unpersist()
    return None


def to_time(day: str, hour: int) -> datetime:
    start = EPOCH + timedelta(days=int(day)) if day.isdigit() else datetime.fromisoformat(day)
    return start.replace(tzinfo=UTC) + timedelta(hours=max(hour, 0))


def month_of(day: str) -> str:
    return to_time(day, 0).strftime("%Y-%m")


def time_rows(series: Series, scan: Scan) -> list[dict[str, Any]]:
    kept = keep_budget(scan.flags, scan.flags["day"].astype(str).map(month_of))
    rows = [
        {
            "row_kind": "time",
            "series": series_name(str(f["entity"]), int(f["hour"])),
            "at": to_time(str(f["day"]), int(f["hour"])),
            "entity_kind": series.kind or None,
            "entity_key": FALLS if f["row"] == FALLS else None,
            "value": float(f["value"]),
            "expected": float(f["expected"]),
            "score": float(f["score"]),
            "flagged": 1,
        }
        for f in kept.to_dict("records")
    ]
    summary: dict[str, Any] = {
        "row_kind": "time_summary",
        "series": series.grain,
        "entity_kind": series.kind or None,
    }
    summary |= {"flagged": len(scan.flags), "eligible": scan.eligible, "sparse": scan.sparse}
    return [*rows, summary]


def scan_spark(series: Series, days: "pd.Index[str]") -> tuple[Scan, DataFrame]:
    totals = series.points.groupBy("entity").agg(sf.sum("weight").alias("value")).toPandas()
    entities = pick_entities(totals.set_index("entity")["value"])
    chosen = series.points.where(sf.col("entity").isin(entities))
    tail = series.grain in MEAN_GRAINS
    results = chosen.groupBy("entity", "hour").applyInPandas(
        lambda g: scan_group(g, days, tail), RESULT_SCHEMA
    )
    return summarize(results.toPandas()), chosen


def judge_spikes(chosen: DataFrame, scan: Scan, days: "pd.Index[str]", tail: bool) -> Judge:
    plan = plan_spikes(scan.mads, len(days))
    keys = sorted({f"{e}\u0000{h}" for (e, h), _, _ in plan})
    tag = sf.concat_ws("\u0000", sf.col("entity"), sf.col("hour").cast("string"))
    points = chosen.where(tag.isin(keys)).toPandas() if keys else pd.DataFrame()
    return Judge.at_least(RECALL, spike_recall(points, plan, days, tail), RECALL_BAR)


def find_days(series: Series) -> Found:
    days = pd.Index(sorted(r["day"] for r in series.points.select("day").distinct().collect()))
    scan, chosen = scan_spark(series, days)
    judge = judge_spikes(chosen, scan, days, series.grain in MEAN_GRAINS)
    series.points.unpersist()
    return Found(time_rows(series, scan), judge)


def read_labels(spark: SparkSession, run: Run, argv: list[str]) -> pd.DataFrame:
    args = parse_labels(argv)
    if not args.entity_column or not args.label_column:
        return pd.DataFrame(columns=["entity_key", "label"])
    source = spark.table(f"{run.catalog}.{NAMESPACE}.ds_{run.dataset}").where(
        sf.col(VERSION) == run.version
    )
    label = sf.col(f"`{args.label_column}`")
    hit = label.cast("string") == args.label_value if args.label_value else label.cast("double") > 0
    mark = sf.when(hit, 1).otherwise(0)
    keyed = source.select(
        sf.col(f"`{args.entity_column}`").cast("string").alias("entity_key"), mark.alias("m")
    )
    out = keyed.groupBy("entity_key").agg((sf.max("m") > 0).alias("label")).toPandas()
    return out


def entity_rows(scored: Scored, labels: pd.DataFrame) -> tuple[list[dict[str, Any]], float | None]:
    rows: list[dict[str, Any]] = [
        {"row_kind": "entity", "entity_kind": scored.kind, "entity_key": str(r["entity_key"])}
        | {"score": float(r["score"]), "flagged": 1}
        for r in scored.flagged.to_dict("records")
    ]
    shares = label_shares(scored, labels)
    summary: dict[str, Any] = {"row_kind": "entity_summary", "entity_kind": scored.kind}
    summary |= {"flagged": len(scored.flagged), "eligible": scored.eligible, "sparse": 0}
    if shares is not None:
        summary |= {"label_share": shares[0], "overall_share": shares[1]}
    ratio = shares[0] / shares[1] if shares and shares[1] > 0 else None
    return [*rows, summary], ratio


def find_entities(spark: SparkSession, run: Run, argv: list[str]) -> Found:
    if not spark.catalog.tableExists(profiles_table(run)):
        return Found([], None)
    profiles = read_profiles(spark, run).select("entity_kind", "entity_key", "measure", "value")
    scored = score_entities(profiles.toPandas())
    labels = read_labels(spark, run, argv) if scored else pd.DataFrame()
    rows: list[dict[str, Any]] = []
    ratios: list[float] = []
    for s in scored:
        part, ratio = entity_rows(s, labels)
        rows += part
        ratios += [] if ratio is None else [ratio]
    judge = Judge.at_least(RATIO, min(ratios), 1.0) if ratios else None
    return Found(rows, judge)


def to_frame(spark: SparkSession, rows: list[dict[str, Any]]) -> DataFrame:
    body = BODIES[FINDER]
    schema = spark_schema(body)
    return spark.createDataFrame([tuple(r.get(n) for n, _ in body) for r in rows], schema)


def choose_judge(days: Found | None, entities: Found) -> Judge:
    if days is not None and days.judge is not None:
        return days.judge
    return entities.judge or Judge(RECALL, 0.0, RECALL_BAR, False)


def halves(argv: list[str]) -> tuple[bool, bool]:
    parser = argparse.ArgumentParser(prog="ceap-anomalies-pick")
    parser.add_argument("--pick", default="")
    raw = parser.parse_known_args(argv)[0].pick
    pick = json.loads(raw) if raw else {}
    return bool(pick.get("timeAnomaly", True)), bool(pick.get("entityAnomaly", True))


def find(spark: SparkSession, run: Run, argv: list[str], db: StateTable) -> int:
    timed, profiled = halves(argv)
    series = read_series(spark, run) if timed else None
    days = find_days(series) if series is not None else None
    entities = find_entities(spark, run, argv) if profiled else Found([], None)
    rows = (days.rows if days else []) + entities.rows
    if not rows:
        record_run(db, run, None, 0, NOTHING)
        return 0
    judge = choose_judge(days, entities)
    written = write_finder(spark, to_frame(spark, rows), run, judge)
    record_run(db, run, judge, written)
    return written


def run(argv: list[str], db: StateTable, spark: SparkSession | None = None) -> int:
    parsed, args = parse_run(argv, FINDER)
    return find(spark or open_session(parsed, args), parsed, argv, db)
