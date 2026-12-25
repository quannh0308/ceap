from __future__ import annotations

import argparse
import json
import sys
from typing import Any

from ceap_jobs.blocks.run import BlockError, Context, Result

WINDOWS = ("train", "calibration", "test")
META = ("row_id", "entity_key", "label_time", "label", "rule", "window")
ROWS_PER_FILE = 500_000
MAX_CLASSES = 50


def export_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-export")
    parser.add_argument("--family", default="")
    parser.add_argument("--inputs", default="[]")
    args, _ = parser.parse_known_args(argv)
    return args


def run_prefix(family: str, run_id: str) -> str:
    return f"sagemaker/{family}/{run_id}"


def media_inputs(raw: str) -> list[dict[str, str]]:
    found = json.loads(raw or "[]") or []
    return [
        {"column": str(f["column"]), "inputKind": str(f["inputKind"])}
        for f in found
        if isinstance(f, dict) and f.get("inputKind") not in (None, "", "tabular")
    ]


def class_list(values: list[Any]) -> list[Any]:
    if len(values) > MAX_CLASSES:
        raise BlockError(
            f"the label has {len(values)} values; the export takes at most {MAX_CLASSES}"
        )
    return sorted(values)


def join_media(spark: Any, rows: Any, spec: dict[str, Any], media: list[dict[str, str]]) -> Any:
    if not media:
        return rows
    from pyspark.sql import functions as sf

    entity = spec["entity"]
    cols = [sf.col(f"`{m['column']}`").cast("string").alias(m["column"]) for m in media]
    source = spark.table(entity["table"]).select(
        sf.col(f"`{entity['key']}`").cast("string").alias("entity_key"), *cols
    )
    return rows.join(source.dropDuplicates(["entity_key"]), "entity_key", "left")


def windowed(rows: Any, cuts: list[float]) -> tuple[Any, dict[str, Any]]:
    from ceap_jobs.brain.outcome import window_of
    from ceap_jobs.deep import split

    if cuts:
        return rows.withColumn("window", window_of(cuts)), {"kind": "time", "cuts": cuts}
    column, chosen = split.spark_windows(rows, "entity_key")
    return rows.withColumn("window", column), chosen


def build_manifest(**parts: Any) -> dict[str, Any]:
    return {"version": 1, "meta": list(META), **parts}


def run_export(ctx: Context) -> Result:
    from pyspark.sql import functions as sf

    from ceap_jobs.blocks.train import brain_spec, purpose_of
    from ceap_jobs.brain.generic import apply_codes, fit_codes, list_features
    from ceap_jobs.brain.outcome import apply_rule, build_rule

    extra = export_args(sys.argv)
    family = extra.family or str(ctx.flow.get("family") or "")
    if not family:
        raise BlockError("the export got no family")
    _, compiled = purpose_of(ctx)
    spec = brain_spec(compiled["brain"])
    target = ctx.output_of("target")["data"]
    table, cuts = str(target["examples"]["table"]), [float(c) for c in target.get("cuts") or []]
    rows = ctx.spark.table(table).where("in_population").where(sf.col("label").isNotNull())
    rows, chosen = windowed(rows, cuts)
    codes = fit_codes(rows.where(sf.col("window") == "train"), spec)
    rows = apply_codes(rows, codes)
    names = [n for n in list_features(rows) if n not in META]
    rule = build_rule(spec, rows.where(sf.col("window") == "train"))
    rows = apply_rule(rule, rows)
    media = media_inputs(extra.inputs)
    rows = join_media(ctx.spark, rows, spec, media)
    rows = rows.withColumn(
        "row_id",
        sf.sha2(
            sf.concat_ws(
                "|", sf.col("entity_key").cast("string"), sf.col("label_time").cast("string")
            ),
            256,
        ),
    )
    keep = rows.select(*META, *names, *[m["column"] for m in media]).cache()
    counts = {r["window"]: int(r["count"]) for r in keep.groupBy("window").count().collect()}
    missing = [w for w in WINDOWS if not counts.get(w)]
    if missing:
        raise BlockError(f"the export has no rows in the {', '.join(missing)} window")
    classes = class_list([r[0] for r in keep.select("label").distinct().collect()])
    prefix = run_prefix(family, ctx.flow["runId"])
    target_uri = f"s3://{ctx.bucket}/{prefix}/target"
    files = max(1, sum(counts.values()) // ROWS_PER_FILE)
    keep.repartition(files, "window").write.mode("overwrite").partitionBy("window").parquet(
        target_uri
    )
    manifest = build_manifest(
        family=family,
        runId=ctx.flow["runId"],
        target=target_uri,
        features=names,
        media=media,
        classes=classes,
        rows=counts,
        cuts=cuts,
        split=chosen,
        codes=codes,
        source=table,
    )
    key = ctx.put(f"{prefix}/target/manifest.json", json.dumps(manifest, default=float).encode())
    total = sum(counts.values())
    words = (
        f"Exported {total:,} labelled rows of {table} for SageMaker: "
        + ", ".join(f"{counts[w]:,} {w}" for w in WINDOWS)
        + f", {len(names)} table columns and {len(media)} media columns."
    )
    data = {
        "export": {"target": target_uri, "manifest": key, "rows": counts, "classes": len(classes)}
    }
    return Result(words, data, (total, total, 0), ctx.glue_cost())
