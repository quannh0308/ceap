import argparse
import json
import time
from dataclasses import dataclass, replace
from datetime import UTC, datetime
from functools import reduce
from typing import Any, Protocol

from pyspark.sql import Column, DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.cube.aggregate import build_base, count_if, finish, rollups, to_rows
from ceap_jobs.cube.frame import c, number, prepare, text
from ceap_jobs.cube.plan import Plan, read_plan
from ceap_jobs.session import Catalog, build_session

NAMESPACE = "ceap"
CUBE_SUFFIX = "__cube"
STATE_PREFIX = "CUBE#"


class StateTable(Protocol):
    def put_item(self, **kwargs: Any) -> Any: ...


class CountsDoNotMatchError(Exception):
    pass


@dataclass(frozen=True)
class Built:
    rows: int
    clean_rows: int
    cells: int
    parts: list[str]
    rules: dict[str, int]


# PLACE_IDS marks a cube whose place ids are whole numbers as text, as a zone lookup keys them.
PLACE_IDS = "whole"


def empty_by_value(df: DataFrame, plan: Plan) -> DataFrame | None:
    """empty_by_value counts each empty column by month and by each value of a small column."""
    if not plan.empty or not plan.by_value:
        return None
    pairs = sf.array(*[sf.struct(sf.lit(v).alias("k"), text(v).alias("v")) for v in plan.by_value])
    long = df.withColumn("_by", sf.explode(pairs))
    aggs = [sf.count(sf.lit(1)).cast("long").alias("rows")]
    aggs += [count_if(c(e).isNull()).alias(f"e{i}") for i, e in enumerate(plan.empty)]
    out = long.groupBy(
        "_part", "_month", sf.col("_by.k").alias("_kind"), sf.col("_by.v").alias("_band")
    ).agg(*aggs)
    return finish(out, "by_value")


def candidate(plan: Plan, name: str) -> Column:
    if name in plan.by_value:
        return text(name)
    v = number(name)
    return sf.when(v.isNull(), "").when(v == 0, "0").when(v > 0, "above 0").otherwise("below 0")


def empty_when(df: DataFrame, plan: Plan) -> DataFrame | None:
    """empty_when counts each empty column by the values of other columns.

    It finds "not set while X is v".
    """
    names = [w for w in plan.when if w not in plan.empty]
    if not plan.empty or not names:
        return None
    pairs = sf.array(
        *[sf.struct(sf.lit(n).alias("k"), candidate(plan, n).alias("v")) for n in names]
    )
    long = df.withColumn("_by", sf.explode(pairs))
    aggs = [sf.count(sf.lit(1)).cast("long").alias("rows")]
    aggs += [count_if(c(e).isNull()).alias(f"e{i}") for i, e in enumerate(plan.empty)]
    out = long.groupBy("_part", sf.col("_by.k").alias("_kind"), sf.col("_by.v").alias("_band")).agg(
        *aggs
    )
    return finish(out, "when")


MIN_TEMPLATE_MATCH = 0.999


def same_copy(a: dict[str, int], b: dict[str, int]) -> bool:
    """same_copy is two template count vectors that agree on at least 99.9% of their rows.

    Log mining may give a few rare lines a new template id in a later run, so exact equality misses
    a copy; the row counts and the counts by level must still be equal.
    """
    rows = sum(a.values())
    shared = sum(min(v, b.get(k, 0)) for k, v in a.items())
    return rows > 0 and rows == sum(b.values()) and shared >= MIN_TEMPLATE_MATCH * rows


def find_repeats(cells: DataFrame, exact: dict[str, Any] | None = None) -> dict[str, Any] | None:
    """find_repeats finds append partitions with the same counts by level and template."""
    levels: dict[str, dict[str, int]] = {}
    templates: dict[str, dict[str, int]] = {}
    for r in cells.groupBy("_part", "kind", "band").agg(sf.sum("rows").alias("n")).collect():
        part, n = str(r["_part"]), int(r["n"])
        levels.setdefault(part, {})[r["kind"]] = levels.get(part, {}).get(r["kind"], 0) + n
        templates.setdefault(part, {})[r["band"]] = n + templates.get(part, {}).get(r["band"], 0)
    at = sf.to_timestamp(
        sf.concat_ws(" ", sf.col("day"), sf.format_string("%02d:00", sf.col("hour"))),
        "yyyy-MM-dd HH:mm",
    )
    spans = exact or {
        str(r["_part"]): r
        for r in cells.groupBy("_part")
        .agg(sf.min(at).alias("lo"), sf.max(at).alias("hi"))
        .collect()
    }
    groups: list[list[str]] = []
    for part in sorted(levels):
        home = next(
            (
                g
                for g in groups
                if levels[g[0]] == levels[part] and same_copy(templates[g[0]], templates[part])
            ),
            None,
        )
        if home is None:
            groups.append([part])
        else:
            home.append(part)
    copies = max(groups, key=len, default=[])
    first = spans.get(copies[0]) if copies else None
    if len(copies) < 2 or first is None or first["lo"] is None:
        return None
    pad = 0 if exact else 3600
    days = ((first["hi"] - first["lo"]).total_seconds() + pad) / 86400
    return {"copies": len(copies), "days": round(days, 1), "parts": copies}


def part_spans(df: DataFrame, plan: Plan) -> dict[str, Any]:
    """part_spans is the first and last time of each append partition, read from its rows."""
    t = c(plan.time).cast("timestamp")
    spans = df.groupBy(c(plan.partition).cast("string").alias("p")).agg(
        sf.min(t).alias("lo"), sf.max(t).alias("hi")
    )
    return {str(r["p"]): r for r in spans.collect()}


def read_pinned(spark: SparkSession, table: str, version: int) -> tuple[DataFrame, str | None]:
    snapshot = read_snapshot(spark, table)
    reader = spark.read.format("iceberg")
    if snapshot:
        reader = reader.option("snapshot-id", snapshot)
    df = reader.load(table).where(sf.col("_dataset_version") == version)
    return df, snapshot


def read_snapshot(spark: SparkSession, table: str) -> str | None:
    try:
        rows = spark.sql(
            f"SELECT snapshot_id FROM {table}.snapshots ORDER BY committed_at DESC LIMIT 1"
        ).collect()
    except Exception:
        return None
    return str(rows[0][0]) if rows else None


def cubed_parts(spark: SparkSession, cube: str, plan: Plan) -> dict[str, int]:
    if not plan.partition or not spark.catalog.tableExists(cube):
        return {}
    done = spark.table(cube).where(
        (sf.col("_dataset_version") == plan.version) & (sf.col("grain") == "base")
    )
    return {
        str(r["_part"]): int(r["n"])
        for r in done.groupBy("_part").agg(sf.sum("rows").alias("n")).collect()
    }


def build(df: DataFrame, plan: Plan) -> tuple[DataFrame, Built]:
    rows = prepare(df, plan)
    base = build_base(rows, plan).cache()
    parts = [base, *rollups(base, rows, plan)]
    for extra in (empty_by_value(rows, plan), empty_when(rows, plan)):
        if extra is not None:
            parts.append(extra)
    cube = reduce(lambda a, b: a.unionByName(b, allowMissingColumns=True), parts)
    out = to_rows(cube, plan)
    totals = (
        base.where(sf.col("grain") == "base")
        .agg(
            sf.sum("rows").alias("rows"),
            sf.sum("clean_rows").alias("clean"),
            sf.count(sf.lit(1)).alias("cells"),
            *[sf.sum(f"r{i}").alias(f"r{i}") for i in range(len(plan.rules))],
        )
        .first()
    )
    t = totals.asDict() if totals else {}
    part_rows = base.where(sf.col("grain") == "base").select("_part").distinct().collect()
    built = Built(
        rows=int(t.get("rows") or 0),
        clean_rows=int(t.get("clean") or 0),
        cells=int(t.get("cells") or 0),
        parts=sorted(str(r["_part"]) for r in part_rows),
        rules={r.name: int(t.get(f"r{i}") or 0) for i, r in enumerate(plan.rules)},
    )
    return out, built


def write_cube(spark: SparkSession, out: DataFrame, cube: str) -> None:
    if not spark.catalog.tableExists(cube):
        out.limit(0).writeTo(cube).using("iceberg").partitionedBy(
            sf.col("_dataset_version"), sf.col("_part")
        ).create()
    have = set(spark.table(cube).columns)
    for field in out.schema.fields:
        if field.name not in have:
            spark.sql(
                f"ALTER TABLE {cube} ADD COLUMN `{field.name}` {field.dataType.simpleString()}"
            )
    out.writeTo(cube).overwritePartitions()


def state_item(plan: Plan, status: str, at: datetime, body: dict[str, Any]) -> dict[str, Any]:
    stamp = at.strftime("%Y-%m-%dT%H:%M:%SZ")
    return {
        "pk": {"S": f"{STATE_PREFIX}{plan.dataset}"},
        "sk": {"S": f"VERSION#{plan.version:06d}"},
        "status": {"S": status},
        "body": {"S": json.dumps({**body, "status": status, "at": stamp}, sort_keys=True)},
        "at": {"S": stamp},
    }


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-cube")
    parser.add_argument("--plan", type=lambda v: read_plan(json.loads(v)), required=True)
    parser.add_argument("--state_table", required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    args, _ = parser.parse_known_args(argv)
    return args


def describe(
    plan: Plan, built: Built, earlier: dict[str, int], snapshot: str | None
) -> dict[str, Any]:
    rows = built.rows + sum(v for k, v in earlier.items() if k not in built.parts)
    return {
        "dataset": plan.dataset,
        "version": plan.version,
        "shape": plan.shape,
        "rows": rows,
        "expected": plan.rows,
        "cleanRows": built.clean_rows,
        "cells": built.cells,
        "parts": built.parts,
        "rules": built.rules,
        "repeats": None,
        "snapshot": snapshot,
        "table": f"ds_{plan.dataset}{CUBE_SUFFIX}",
        "timeFrom": f"{plan.time_from.dataset}.{plan.time_from.column}" if plan.time_from else "",
        "placeIds": PLACE_IDS if plan.shape == "trip" and plan.place else "",
    }


LINKED_TIME = "_linked_time"


def link_time(
    spark: SparkSession, df: DataFrame, plan: Plan, namespace: str
) -> tuple[DataFrame, Plan]:
    """link_time reads each row's time from its linked row, such as an order's purchase date."""
    link = plan.time_from
    if link is None or link.key not in df.columns:
        return df, plan
    parent, _ = read_pinned(spark, f"{namespace}.ds_{link.dataset}", link.version)
    times = parent.select(c(link.key), c(link.column).alias(LINKED_TIME)).dropDuplicates([link.key])
    return df.join(times, on=link.key, how="left"), replace(
        plan, time=LINKED_TIME, time_kind="calendar"
    )


def run(argv: list[str], db: StateTable, spark: SparkSession | None = None) -> dict[str, Any]:
    args = parse_args(argv)
    plan: Plan = args.plan
    spark = spark or build_session(
        "ceap-cube", Catalog(args.catalog, args.catalog_id, args.warehouse)
    )
    source = f"{args.catalog}.{NAMESPACE}.ds_{plan.dataset}"
    cube = source + CUBE_SUFFIX
    started = time.time()
    df, snapshot = read_pinned(spark, source, plan.version)
    df, plan = link_time(spark, df, plan, f"{args.catalog}.{NAMESPACE}")
    if plan.partition and plan.partition not in df.columns:
        plan = replace(plan, partition="")
    spans = part_spans(df, plan) if plan.shape == "log" and plan.partition and plan.time else None
    earlier = cubed_parts(spark, cube, plan)
    if earlier:
        df = df.where(~c(plan.partition).cast("string").isin(*earlier.keys()))
    out, built = build(df, plan)
    body = describe(plan, built, earlier, snapshot)
    if body["rows"] != plan.rows:
        body["reason"] = (
            f"counts do not match: the cube holds {body['rows']:,} rows, the version {plan.rows:,}"
        )
        db.put_item(
            TableName=args.state_table, Item=state_item(plan, "failed", datetime.now(UTC), body)
        )
        raise CountsDoNotMatchError(body["reason"])
    if built.parts or not earlier:
        write_cube(spark, out, cube)
    if plan.shape == "log" and plan.partition:
        cells = spark.table(cube).where(
            (sf.col("_dataset_version") == plan.version) & (sf.col("grain") == "base")
        )
        body["repeats"] = find_repeats(cells, spans)
    body["seconds"] = round(time.time() - started)
    db.put_item(TableName=args.state_table, Item=state_item(plan, "built", datetime.now(UTC), body))
    return body
