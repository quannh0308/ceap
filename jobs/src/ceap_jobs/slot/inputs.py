"""Writes the slot input of one run in its own namespace, from the outcome's pinned version.

The shared lake holds only the __h hash of a personal column, never the raw value. The copy keeps
it so: a column that has an __h twin is dropped, as are the label, the leakage columns and CEAP's
own columns. A model slot gets its examples with labels for train and calibration, and the test
window with no label; the test labels stay in the CEAP namespace.
"""

import re
from typing import Any

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.brain.generic import (
    Spec,
    apply_codes,
    build_features,
    epoch,
    fit_codes,
    keys_of,
    list_features,
    quote,
    read_rows,
)
from ceap_jobs.brain.outcome import (
    CALIBRATION,
    TEST,
    TRAIN,
    count_windows,
    draw_sample,
    find_cuts,
    window_of,
)
from ceap_jobs.personal.split import HASH_SUFFIX
from ceap_jobs.slot.names import CUTS, MODEL, SCORE, base_table, slot_table

CUT_SHARES = (0.25, 0.5, 0.75)
WORD = re.compile(r"[A-Za-z_][A-Za-z0-9_]*")


def label_columns(spec: Spec, columns: list[str]) -> set[str]:
    words = set(WORD.findall(str(spec["label"]["condition"])))
    return {c for c in columns if c in words}


def hidden_columns(spec: Spec, columns: list[str]) -> set[str]:
    raw_personal = {c for c in columns if f"{c}{HASH_SUFFIX}" in columns}
    own = {c for c in columns if c.startswith("_")}
    return label_columns(spec, columns) | set(spec.get("leakage") or []) | raw_personal | own


def features_input(df: DataFrame, spec: Spec) -> DataFrame:
    """The rows an app sees: its entity key and label time first, then every column it may read."""
    kept = [c for c in df.columns if c not in hidden_columns(spec, df.columns)]
    key = sf.concat_ws("|", *[quote(k).cast("string") for k in keys_of(spec)])
    t = epoch(df, spec["entity"]["time"])
    return df.select(key.alias("entity_key"), t.alias("label_time"), *[quote(c) for c in kept])


def pick_leak_cuts(rows: DataFrame, cuts: list[float]) -> list[float]:
    """Three cut times inside the test window, at its 25th, 50th and 75th row percentiles."""
    test = rows.where(sf.col("label_time") >= cuts[1])
    picked = test.approxQuantile("label_time", list(CUT_SHARES), 0.0001)
    return sorted({float(v) for v in picked})[:CUTS]


def write_base(spark: SparkSession, catalog: str, spec: Spec) -> DataFrame:
    table = base_table(catalog, spec)
    build_features(read_rows(spark, catalog, spec), spec).writeTo(table).using(
        "iceberg"
    ).createOrReplace()
    return spark.table(table)


def write_score_input(spark: SparkSession, catalog: str, spec: Spec, run: str) -> dict[str, Any]:
    """The new version's rows for the champion app, once: a score run has no cuts and no judge."""
    write_base(spark, catalog, spec)
    rows = features_input(read_rows(spark, catalog, spec), spec)
    rows.writeTo(slot_table(run, "in")).using("iceberg").createOrReplace()
    return {"inputRows": spark.table(slot_table(run, "in")).count()}


def write_features_inputs(
    spark: SparkSession, catalog: str, spec: Spec, run: str
) -> dict[str, Any]:
    base = write_base(spark, catalog, spec)
    cuts = find_cuts(base.where("in_population"))
    leak_cuts = pick_leak_cuts(base.where("in_population"), cuts)
    rows = features_input(read_rows(spark, catalog, spec), spec)
    rows.writeTo(slot_table(run, "in")).using("iceberg").createOrReplace()
    for i, t in enumerate(leak_cuts, start=1):
        cut = rows.where(sf.col("label_time") < sf.lit(t))
        cut.writeTo(slot_table(run, f"cut{i}_in")).using("iceberg").createOrReplace()
    columns = [c for c in rows.columns if c not in ("entity_key", "label_time")]
    return {
        "cuts": cuts,
        "leakCuts": leak_cuts,
        "inputRows": spark.table(slot_table(run, "in")).count(),
        "inputColumns": columns,
    }


def weight_sample(sample: DataFrame, counts: dict[str, dict[str, int]]) -> DataFrame:
    """Gives each kept row the weight that restores its window's true counts."""
    kept = {
        (r["window"], int(r["label"])): int(r["count"])
        for r in sample.groupBy("window", "label").count().collect()
    }
    weight = sf.lit(1.0)
    for (w, y), n in kept.items():
        true = counts[w]["positives" if y == 1 else "negatives"]
        hit = (sf.col("window") == w) & (sf.col("label") == y)
        weight = sf.when(hit, sf.lit(true / n)).otherwise(weight)
    return sample.withColumn("weight", weight)


def write_model_inputs(
    spark: SparkSession, catalog: str, spec: Spec, run: str, mode: str = "full"
) -> dict[str, Any]:
    base = write_base(spark, catalog, spec).where("in_population")
    cuts = find_cuts(base)
    rows = base.withColumn("window", window_of(cuts))
    counts = count_windows(rows)
    codes = fit_codes(rows.where(sf.col("window") == TRAIN), spec)
    rows = apply_codes(rows, codes)
    names = list_features(rows)
    keys = ["entity_key", "label_time"]
    sample = weight_sample(draw_sample(rows, counts, mode), counts)
    fit = sample.select(*keys, "window", "label", "weight", *names)
    fit.writeTo(slot_table(run, "fit")).using("iceberg").createOrReplace()
    test = rows.where(sf.col("window") == TEST).select(*keys, *names)
    test.writeTo(slot_table(run, "test")).using("iceberg").createOrReplace()
    sizes = {r["window"]: int(r["count"]) for r in fit.groupBy("window").count().collect()}
    return {
        "cuts": cuts,
        "codes": codes,
        "features": names,
        "counts": counts,
        "sample": {w: sizes.get(w, 0) for w in (TRAIN, CALIBRATION)},
        "testRows": spark.table(slot_table(run, "test")).count(),
    }


def write_inputs(
    spark: SparkSession, catalog: str, spec: Spec, run: str, stage: str, mode: str = ""
) -> dict[str, Any]:
    if mode == SCORE:
        return write_score_input(spark, catalog, spec, run)
    if stage == MODEL:
        return write_model_inputs(spark, catalog, spec, run)
    return write_features_inputs(spark, catalog, spec, run)
