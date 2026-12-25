from __future__ import annotations

import argparse
import json
import re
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


def join_media(spark: Any, rows: Any, source: dict[str, Any], media: list[dict[str, str]]) -> Any:
    if not media:
        return rows
    from pyspark.sql import functions as sf

    from ceap_jobs.brain.generic import read_rows

    table = read_rows(spark, source["catalog"], {"label": source})
    key = sf.concat_ws("|", *[sf.col(f"`{k}`").cast("string") for k in source["key"]])
    cols = [sf.col(f"`{m['column']}`").cast("string").alias(m["column"]) for m in media]
    found = table.select(key.alias("entity_key"), *cols).dropDuplicates(["entity_key"])
    return rows.join(found, "entity_key", "left")


def label_source(kind: str, compiled: dict[str, Any], origin: str, catalog: str) -> dict[str, Any]:
    """The spec of the label and the table its example rows come from, for each label kind a
    classify recipe compiles to: a column label reads its own table, an event label its orders."""
    from ceap_jobs.blocks import event
    from ceap_jobs.blocks.train import brain_spec
    from ceap_jobs.brain.generic import keys_of

    if kind == "column":
        spec = brain_spec(compiled["brain"])
        label = spec["label"]
        return {
            "spec": spec,
            "table": label["table"],
            "version": int(label["version"]),
            "key": keys_of(spec),
            "condition": str(label["condition"]),
            "catalog": catalog,
        }
    if kind == "event":
        plan = event.plan_of(compiled, origin)
        orders = plan["orders"]
        return {
            "spec": event.spec_of(plan["outcomes"][0]),
            "table": orders["dataset"],
            "version": int(orders["version"]),
            "key": [orders["key"]],
            "condition": "",
            "catalog": catalog,
        }
    raise BlockError(
        f"the window export takes a classify recipe with a column or event label; "
        f"a {kind} recipe has no export yet"
    )


def condition_columns(condition: str) -> set[str]:
    """The column names a label condition reads, with its quoted values taken out."""
    bare = re.sub(r"'(?:[^']|'')*'|\"[^\"]*\"", " ", condition)
    return set(re.findall(r"[A-Za-z_][A-Za-z0-9_]*", bare.replace("`", " ")))


def column_of(name: str, spec: dict[str, Any]) -> str:
    """The source column a feature reads its values from, or '' for the clock, history counts
    and features an event label builds from its plan."""
    from ceap_jobs.brain.generic import safe_name

    for c in spec.get("numbers") or []:
        if name == f"r_{safe_name(c)}":
            return str(c)
    for c in spec.get("categories") or []:
        if name == f"c_{safe_name(c)}":
            return str(c)
    for c in [*(spec.get("amounts") or []), *(spec.get("distinct") or [])]:
        if name.startswith("h_") and f"_{safe_name(c)}_" in name:
            return str(c)
    return ""


def pick_features(
    names: list[str], spec: dict[str, Any], condition: str, empty: set[str]
) -> tuple[list[str], list[dict[str, str]]]:
    """The features a model may learn from, and each one left out with its column and rule: a
    feature read from a leakage column or a column of the label condition gives the label away,
    and one with no value or one value in the train window tells it nothing."""
    leakage = {str(c) for c in spec.get("leakage") or []}
    label = condition_columns(condition)
    kept: list[str] = []
    dropped: list[dict[str, str]] = []
    for n in names:
        column = column_of(n, spec)
        rule = (
            "leakage"
            if column and column in leakage
            else "label"
            if column and column in label
            else "empty"
            if n in empty
            else ""
        )
        if rule:
            dropped.append({"feature": n, "column": column, "rule": rule})
        else:
            kept.append(n)
    return kept, dropped


def blocked_baseline(columns: list[str], spec: dict[str, Any], condition: str) -> list[str]:
    """The category columns a baseline may not rate: a leakage column or a column of the label
    condition would give the baseline the label, unless the recipe's own rule names it."""
    from ceap_jobs.brain.generic import safe_name

    named = {str(c) for c in (spec.get("rule") or {}).get("columns") or []}
    banned = ({str(c) for c in spec.get("leakage") or []} | condition_columns(condition)) - named
    keys = {f"k_{safe_name(c)}" for c in banned}
    return [c for c in columns if c in keys]


RULE_WORDS = {
    "leakage": "it is a leakage column",
    "label": "the label condition reads it",
    "empty": "it has no value or one value in the train window",
}


def refusal(spec: dict[str, Any], time: str, kept: list[str], dropped: list[dict[str, str]]) -> str:
    """Why an export with no feature from the data refuses to train, or '' when it has one: the
    calendar of the label time alone describes no row."""
    if any(not n.startswith("t_") for n in kept):
        return ""
    named = [c for r in ("numbers", "categories", "amounts", "distinct") for c in spec.get(r) or []]
    parts = [
        f"the recipe names {len(named)} feature columns"
        + (f" ({', '.join(sorted(set(map(str, named))))})" if named else "")
    ]
    for d in dropped:
        what = f"{d['feature']} (column {d['column']})" if d["column"] else d["feature"]
        parts.append(f"{what} is left out because {RULE_WORDS[d['rule']]}")
    leakage = sorted(str(c) for c in spec.get("leakage") or [])
    if leakage:
        parts.append(f"the leakage columns {', '.join(leakage)} are never features")
    clock = ", ".join(kept)
    parts.append(f"only the clock of {time} is left ({clock})" if kept else "no feature is left")
    return (
        "the export has no feature from the data, so no model trains: "
        + "; ".join(parts)
        + ". Name a number or category column in the features block, or add a text or object input."
    )


def empty_features(train: Any, names: list[str]) -> set[str]:
    """The features with no value, or the same value on every row, in the train window."""
    if not names:
        return set()
    from pyspark.sql import functions as sf

    aggs = []
    for i, n in enumerate(names):
        col = sf.col(f"`{n}`")
        aggs += [sf.min(col).alias(f"lo{i}"), sf.max(col).alias(f"hi{i}")]
    row = train.agg(*aggs).collect()[0]
    return {
        n for i, n in enumerate(names) if row[f"lo{i}"] is None or row[f"lo{i}"] == row[f"hi{i}"]
    }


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
    extra = export_args(sys.argv)
    family = extra.family or str(ctx.flow.get("family") or "")
    if not family:
        raise BlockError("the export got no family")
    from ceap_jobs.blocks.train import purpose_of

    kind, compiled = purpose_of(ctx)
    source = label_source(kind, compiled, str(ctx.flow.get("origin") or ""), ctx.args.catalog)
    target = ctx.output_of("target")["data"]
    table, cuts = str(target["examples"]["table"]), [float(c) for c in target.get("cuts") or []]
    media = media_inputs(extra.inputs)
    rows, parts = feature_rows(ctx, source, table, cuts, media)
    keep, counts, repeats = unique_rows(rows)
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
        labelKind=kind,
        media=media,
        classes=classes,
        rows=counts,
        repeats=repeats,
        cuts=cuts,
        source=table,
        **parts,
    )
    key = ctx.put(f"{prefix}/target/manifest.json", json.dumps(manifest, default=float).encode())
    return export_result(ctx, manifest, key, len(classes))


def feature_rows(
    ctx: Context, source: dict[str, Any], table: str, cuts: list[float], media: list[dict[str, str]]
) -> tuple[Any, dict[str, Any]]:
    """The labelled rows with their window, the features a model may learn from, the baseline
    columns, the media columns and row_id; refused here when no feature from the data is left."""
    from pyspark.sql import functions as sf

    from ceap_jobs.brain.generic import apply_codes, fit_codes, list_features
    from ceap_jobs.brain.outcome import apply_rule, build_rule

    spec = source["spec"]
    rows = ctx.spark.table(table).where("in_population").where(sf.col("label").isNotNull())
    rows, chosen = windowed(rows, cuts)
    codes = fit_codes(rows.where(sf.col("window") == "train"), spec)
    rows = apply_codes(rows, codes)
    found = [n for n in list_features(rows) if n not in META]
    empty = empty_features(rows.where(sf.col("window") == "train"), found)
    names, dropped = pick_features(found, spec, source["condition"], empty)
    time = str((spec.get("entity") or {}).get("time") or "the label time")
    why = "" if media else refusal(spec, time, names, dropped)
    if why:
        raise BlockError(why)
    rows = rows.drop(*blocked_baseline(rows.columns, spec, source["condition"]))
    rows = apply_rule(build_rule(spec, rows.where(sf.col("window") == "train")), rows)
    rows = join_media(ctx.spark, rows, source, media)
    key = sf.concat_ws(
        "|", sf.col("entity_key").cast("string"), sf.col("label_time").cast("string")
    )
    rows = rows.withColumn("row_id", sf.sha2(key, 256))
    baseline = [c for c in rows.columns if c.startswith("k_") or c == "rule_given"]
    picked = rows.select(*META, *names, *baseline, *[m["column"] for m in media])
    parts = {
        "features": names,
        "dropped": dropped,
        "split": chosen,
        "codes": codes,
        "rule": spec.get("rule") or {},
    }
    return picked, parts


def unique_rows(rows: Any) -> tuple[Any, dict[str, int], int]:
    """The rows with each row_id once, their count per window and how many repeats were removed;
    refused when a window still repeats a row_id or has no rows."""
    before = rows.count()
    keep = one_row_per_id(rows).cache()
    counts = {r["window"]: int(r["count"]) for r in keep.groupBy("window").count().collect()}
    again = repeated_ids(keep)
    if again:
        raise BlockError(f"the export still holds {again:,} repeated row_id values in one window")
    missing = [w for w in WINDOWS if not counts.get(w)]
    if missing:
        raise BlockError(f"the export has no rows in the {', '.join(missing)} window")
    return keep, counts, before - sum(counts.values())


def export_result(ctx: Context, manifest: dict[str, Any], key: str, classes: int) -> Result:
    counts, dropped, repeats = manifest["rows"], manifest["dropped"], manifest["repeats"]
    total = sum(counts.values())
    left = f"; {len(dropped)} left out ({describe_dropped(dropped)})" if dropped else ""
    if repeats:
        left += f"; {repeats:,} rows that repeated a row_id were removed"
    words = (
        f"Exported {total:,} labelled rows of {manifest['source']} for SageMaker: "
        + ", ".join(f"{counts[w]:,} {w}" for w in WINDOWS)
        + f", {len(manifest['features'])} table columns{left}"
        + f" and {len(manifest['media'])} media columns."
    )
    data = {
        "export": {
            "target": manifest["target"],
            "manifest": key,
            "rows": counts,
            "classes": classes,
            "features": len(manifest["features"]),
            "dropped": dropped,
            "repeats": repeats,
        }
    }
    return Result(words, data, (total, total, 0), ctx.glue_cost())


def one_row_per_id(rows: Any) -> Any:
    """One row per row_id: rows that share an entity key and label time collapse to the one whose
    values hash lowest, so the same data always keeps the same row."""
    from pyspark.sql import Window
    from pyspark.sql import functions as sf

    values = sf.sha2(sf.to_json(sf.struct(*[sf.col(f"`{c}`") for c in rows.columns])), 256)
    order = Window.partitionBy("row_id").orderBy(values)
    return rows.withColumn("_n", sf.row_number().over(order)).where("_n = 1").drop("_n")


def repeated_ids(rows: Any) -> int:
    """How many row_id values appear more than once in one window."""
    from pyspark.sql import functions as sf

    return int(rows.groupBy("window", "row_id").count().where(sf.col("count") > 1).count())


def describe_dropped(dropped: list[dict[str, str]]) -> str:
    by: dict[str, list[str]] = {}
    for d in dropped:
        by.setdefault(d["rule"], []).append(d["feature"])
    return "; ".join(f"{', '.join(v)}: {RULE_WORDS[k]}" for k, v in by.items())
