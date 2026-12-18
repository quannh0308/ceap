"""Checks a slot app's output and judges it, with CEAP's own numbers, never the app's.

The default stage learns on the same version, the same windows and the same test rows in the
same run, so the app is judged against the rule baseline and against the default. An app becomes
the stage of its outcome only as champion: it passes the gate against the rule and its gap over
the default has a lower bound above 0.
"""

import json
import math
import time
from typing import Any

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.brain.generic import Spec, apply_codes, safe_name
from ceap_jobs.brain.outcome import (
    CALIBRATION,
    TEST,
    TRAIN,
    Items,
    Loader,
    Objects,
    Trainer,
    apply_rule,
    build_cells,
    build_rule,
    calibrate,
    champion_of,
    fit_isotonic,
    learn,
    outcome_sk,
    put_blob,
    read_blob,
    reference_of,
    save_run,
    score_rows,
    shares_of,
    window_of,
)
from ceap_jobs.slot.names import (
    CUTS,
    FEATURES,
    KEYS,
    MODEL,
    app_table,
    base_table,
    models_prefix,
    slot_sk,
    slot_table,
)
from ceap_jobs.trust.bins import judge_cells

MAX_FEATURES = 200
LEAK_KEYS = 10_000
TOLERANCE = 1e-9
RESERVED = {"label", "in_population", "window", "weight", "score", "chance", "rule"}
NUMBER_TYPES = ("double", "float", "int", "bigint", "smallint", "tinyint", "decimal", "boolean")


def kinds_of(df: DataFrame) -> tuple[list[str], list[str], list[str]]:
    """Splits an app's columns into numbers, categories and the columns CEAP refuses."""
    numbers, categories, refused = [], [], []
    for name, kind in df.dtypes:
        if name in KEYS:
            continue
        if name.lower() in RESERVED or name.startswith("_"):
            refused.append(f"{name} (a name CEAP keeps)")
        elif kind.startswith(NUMBER_TYPES):
            numbers.append(name)
        elif kind == "string":
            categories.append(name)
        else:
            refused.append(f"{name} ({kind})")
    return numbers, categories, refused


def check_output(out: DataFrame, rows: DataFrame) -> list[str]:
    """The contract: one row per input row, keyed by entity key and label time."""
    problems = []
    kinds = dict(out.dtypes)
    if kinds.get("entity_key") != "string" or not str(kinds.get("label_time", "")).startswith(
        NUMBER_TYPES
    ):
        return ["the output needs entity_key (string) and label_time (a number)"]
    numbers, categories, refused = kinds_of(out)
    if refused:
        problems.append("columns that are not numbers or categories: " + ", ".join(refused))
    if not numbers and not categories:
        problems.append("the output has no feature column")
    if len(numbers) + len(categories) > MAX_FEATURES:
        problems.append(f"the output has more than {MAX_FEATURES} feature columns")
    keys = out.select(*KEYS)
    want, got = rows.count(), out.count()
    missing = rows.select(*KEYS).subtract(keys).count()
    if got != want or missing:
        problems.append(
            f"the output has {got:,} rows for {want:,} input rows; {missing:,} keys miss"
        )
    return problems


def same_value(a: Any, b: Any) -> bool:
    if a is None or b is None:
        return a is None and b is None
    if isinstance(a, int | float) and isinstance(b, int | float):
        fa, fb = float(a), float(b)
        if math.isnan(fa) or math.isnan(fb):
            return math.isnan(fa) and math.isnan(fb)
        return abs(fa - fb) <= TOLERANCE * max(1.0, abs(fa))
    return bool(a == b)


def leak_check(
    spark: SparkSession, catalog: str, run: str, cuts: list[float], sample: int = LEAK_KEYS
) -> dict[str, Any]:
    """Fails the app when a row before a cut has other features than in the full run."""
    full = spark.table(slot_table(run, "feat"))
    columns = [c for c in full.columns if c not in KEYS]
    out: dict[str, Any] = {"cuts": cuts, "compared": 0, "passed": True}
    for i, t in enumerate(cuts[:CUTS], start=1):
        before = full.where(sf.col("label_time") < sf.lit(t))
        picked = before.select("entity_key").distinct().orderBy(sf.rand(7)).limit(sample)
        left = before.join(picked, "entity_key")
        right = spark.table(slot_table(run, f"cut{i}_feat")).select(
            *KEYS, *[sf.col(c).alias(f"cut__{c}") for c in columns]
        )
        joined = left.join(right, list(KEYS), "left").collect()
        out["compared"] += len(joined)
        for r in joined:
            for c in columns:
                if not same_value(r[c], r[f"cut__{c}"]):
                    out |= {"passed": False, "cut": t, "column": c, "key": r["entity_key"]}
                    out["reason"] = (
                        f"the feature {c} of {r['entity_key']} at {r['label_time']} is "
                        f"{r[c]!r} in the full run but {r[f'cut__{c}']!r} with rows from {t} on "
                        "removed, so it reads later rows"
                    )
                    return out
    return out


def copy_out(spark: SparkSession, catalog: str, spec: Spec, app: str, run: str) -> tuple[str, Spec]:
    """Writes the app's features beside CEAP's labels and rule columns, with its spec."""
    out = spark.table(slot_table(run, "feat"))
    numbers, categories, _ = kinds_of(out)
    base = spark.table(base_table(catalog, spec))
    kept = ["entity_key", "label_time", "label", "in_population"]
    kept += [c for c in base.columns if c.startswith("k_")]
    renamed = [sf.col(c).cast("double").alias(f"r_{safe_name(c)}") for c in numbers]
    renamed += [sf.col(c).alias(f"k_app_{safe_name(c)}") for c in categories]
    rows = pair_rows(base.select(*kept), out.select(*KEYS, *renamed))
    table = app_table(catalog, spec, app)
    rows.writeTo(table).using("iceberg").createOrReplace()
    app_spec = spec | {"categories": [f"app_{safe_name(c)}" for c in categories]}
    return table, app_spec


def unique_rows(df: DataFrame) -> DataFrame:
    once = df.groupBy(*KEYS).count().where("count = 1").select(*KEYS)
    return df.join(once, list(KEYS))


def pair_rows(base: DataFrame, features: DataFrame) -> DataFrame:
    """Pairs CEAP's rows with the app's features on keys that name one row on each side, so a key
    two rows share never scores twice."""
    return unique_rows(base).join(unique_rows(features), list(KEYS))


def compare(app: DataFrame, default: DataFrame, draws: int) -> dict[str, Any]:
    """The app's test scores against the default's on the same rows."""
    test = unique_rows(app.select(*KEYS, "label", "score", "chance")).join(
        unique_rows(default.select(*KEYS, sf.col("score").alias("rule"))), list(KEYS)
    )
    j = judge_cells(build_cells(test), draws=draws)
    gap = "pr_auc" if j["rare"] else "auc"
    return {
        "rows": test.count(),
        "rare": j["rare"],
        "gapLow": j[f"{gap}_low"],
        "gapHigh": j[f"{gap}_high"],
        "beats": bool(j[f"{gap}_low"] > 0),
    }


def numbers_of(j: dict[str, Any]) -> dict[str, Any]:
    return {
        "prAuc": j["pr_auc"],
        "recall": j["recall_at_budget"],
        "auc": j["auc"],
        "calibration": j["calibration"],
        "rulePrAuc": j["rule_pr_auc"],
        "passed": j["passed"],
        "failed": j["failed"],
    }


def read_report(s3: Objects, bucket: str, app: str, run: str) -> dict[str, Any]:
    try:
        raw = s3.get_object(Bucket=bucket, Key=f"{models_prefix(app, run)}/report.json")
    except Exception:
        return {}
    report: dict[str, Any] = json.loads(raw["Body"].read())
    return report


def verdict(card: dict[str, Any], vs: dict[str, Any], promotable: bool) -> tuple[bool, str]:
    if not card["passed"]:
        return False, "it did not pass the gate against the rule: " + "; ".join(card["failed"])
    span = f"gap over the default {vs['gapLow']:+.3f} to {vs['gapHigh']:+.3f}"
    if not vs["beats"]:
        return False, f"it passed the gate but did not beat the default ({span})"
    if not promotable:
        return (
            False,
            f"it beat the default ({span}), but a scores-only model cannot score a new version, "
            "so it is not promoted",
        )
    return True, f"it beat the default ({span}) and is now the stage of this outcome"


def judge_features(
    spark: SparkSession,
    catalog: str,
    spec: Spec,
    slot: dict[str, Any],
    run: str,
    card: dict[str, Any],
    learner: tuple[Trainer, Loader, int],
) -> tuple[dict[str, Any], dict[str, Any] | None]:
    train, load, draws = learner
    problems = check_output(
        spark.table(slot_table(run, "feat")), spark.table(slot_table(run, "in"))
    )
    if problems:
        return {
            "state": "failed",
            "reason": "the app's output breaks the contract: " + "; ".join(problems),
        }, None
    leak = leak_check(spark, catalog, run, card.get("leakCuts") or [])
    if not leak["passed"]:
        return {"state": "leaked", "reason": leak["reason"], "leak": leak}, None
    table, app_spec = copy_out(spark, catalog, spec, slot["app"], run)
    cuts = card["cuts"]
    default = learn(
        spark, catalog, spec, "full", train, load, draws, table=base_table(catalog, spec), cuts=cuts
    )
    result = learn(spark, catalog, app_spec, "full", train, load, draws, table=table, cuts=cuts)
    if result["state"] == "refused":
        return {"state": "refused", "reason": result["reason"], "leak": leak}, None
    vs = compare(result["_scored"], default["_scored"], draws)
    out = numbers_of(result["judge"]) | {
        "leak": leak,
        "suspected": result["suspected"],
        "drivers": result["drivers"],
        "testRows": result["testRows"],
        "defaultPrAuc": default["judge"]["pr_auc"],
        "defaultAuc": default["judge"]["auc"],
        "gapLow": vs["gapLow"],
        "gapHigh": vs["gapHigh"],
        "features": result["features"],
    }
    return out, result


def score_model_rows(
    spark: SparkSession,
    catalog: str,
    spec: Spec,
    slot: dict[str, Any],
    run: str,
    card: dict[str, Any],
    load: Loader,
    s3: Objects,
    bucket: str,
) -> tuple[DataFrame | None, str, dict[str, Any]]:
    """The app's calibrated chances on every test row, with CEAP's kept test labels."""
    base = spark.table(base_table(catalog, spec)).where("in_population")
    rows = apply_codes(base.withColumn("window", window_of(card["cuts"])), card.get("codes") or {})
    labelled = unique_rows(rows.select(*KEYS, "window", "label"))
    extra: dict[str, Any] = {}
    if slot.get("output") == "trees":
        prefix = models_prefix(slot["app"], run)
        raw = s3.get_object(Bucket=bucket, Key=f"{prefix}/trees.json")["Body"].read()
        names = json.loads(
            s3.get_object(Bucket=bucket, Key=f"{prefix}/features.json")["Body"].read()
        )
        held = rows.where(sf.col("window").isin(CALIBRATION, TEST)).select(
            *KEYS, "window", "label", *names
        )
        flat = {"x": [0.0, 1.0], "y": [0.0, 1.0]}
        scored = score_rows(held, names, raw, flat, load)
        extra = {"modelUri": f"s3://{bucket}/{prefix}/trees.json", "features": names, "raw": raw}
    else:
        scores = spark.table(slot_table(run, "scores"))
        kinds = dict(scores.dtypes)
        if kinds.get("entity_key") != "string" or not str(kinds.get("score", "")).startswith(
            NUMBER_TYPES
        ):
            return (
                None,
                "the scores table needs entity_key (string), label_time and score (a number)",
                {},
            )
        weights = unique_rows(spark.table(slot_table(run, "fit")).select(*KEYS, "weight"))
        scored = labelled.join(
            unique_rows(scores.select(*KEYS, sf.col("score").cast("double"))), list(KEYS)
        ).join(weights, list(KEYS), "left")
    test_rows = labelled.where(sf.col("window") == TEST).count()
    tested = scored.where(sf.col("window") == TEST).count()
    if tested < test_rows:
        return None, f"the app scored {tested:,} of {test_rows:,} test rows", {}
    weight = (
        sf.coalesce(sf.col("weight"), sf.lit(1.0)) if "weight" in scored.columns else sf.lit(1.0)
    )
    check = (
        scored.where(sf.col("window") == CALIBRATION)
        .select("score", "label", weight.alias("w"))
        .toPandas()
    )
    if len(check) and check["label"].nunique() == 2:
        calibrator = fit_isotonic(
            check["score"].to_numpy(float),
            check["label"].to_numpy(float),
            check["w"].to_numpy(float),
        )
    else:
        calibrator = {"method": "identity", "x": [0.0, 1.0], "y": [0.0, 1.0]}
    xs, ys = calibrator["x"], calibrator["y"]
    chance = sf.udf(
        lambda s: float(calibrate({"x": xs, "y": ys}, s)) if s is not None else None, "double"
    )
    test = scored.where(sf.col("window") == TEST).withColumn("chance", chance(sf.col("score")))
    extra["calibrator"] = calibrator
    return test, "", extra


def judge_model(
    spark: SparkSession,
    catalog: str,
    spec: Spec,
    slot: dict[str, Any],
    run: str,
    card: dict[str, Any],
    learner: tuple[Trainer, Loader, int],
    s3: Objects,
    bucket: str,
) -> tuple[dict[str, Any], dict[str, Any] | None]:
    train, load, draws = learner
    test, problem, extra = score_model_rows(spark, catalog, spec, slot, run, card, load, s3, bucket)
    if test is None:
        return {
            "state": "failed",
            "reason": "the app's output breaks the contract: " + problem,
        }, None
    base = spark.table(base_table(catalog, spec)).where("in_population")
    rows = base.withColumn("window", window_of(card["cuts"]))
    rule = build_rule(spec, rows.where(sf.col("window") == TRAIN))
    ruled = apply_rule(rule, rows.where(sf.col("window") == TEST)).select(*KEYS, "rule")
    app = test.join(unique_rows(ruled), list(KEYS)).cache()
    j = judge_cells(build_cells(app), draws=draws)
    default = learn(
        spark,
        catalog,
        spec,
        "full",
        train,
        load,
        draws,
        table=base_table(catalog, spec),
        cuts=card["cuts"],
    )
    vs = compare(app, default["_scored"], draws)
    out = numbers_of(j) | {
        "testRows": app.count(),
        "defaultPrAuc": default["judge"]["pr_auc"],
        "defaultAuc": default["judge"]["auc"],
        "gapLow": vs["gapLow"],
        "gapHigh": vs["gapHigh"],
    }
    if "raw" not in extra:
        return out, None
    names = extra["features"]
    result = {
        "mode": "full",
        "state": "passed" if j["passed"] else "failed",
        "judge": j,
        "rule": rule.words,
        "counts": card.get("counts"),
        "cuts": card["cuts"],
        "codes": card.get("codes"),
        "features": names,
        "calibrator": extra["calibrator"],
        "modelUri": extra["modelUri"],
        "drivers": [],
    }
    scored = app.join(rows.where(sf.col("window") == TEST).select(*KEYS, *names), list(KEYS))
    result["reference"] = reference_of(scored, names[:20])
    result["referenceShares"] = shares_of(scored, result["reference"])
    return out, result


def judge_slot(
    spark: SparkSession,
    catalog: str,
    db: Items,
    table: str,
    s3: Objects,
    bucket: str,
    spec: Spec,
    slot: dict[str, Any],
    run: str,
    learner: tuple[Trainer, Loader, int],
) -> dict[str, Any]:
    stamp = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    pk, sk = f"BRAIN#{spec['dataset']}", slot_sk(spec, slot["app"])
    card = read_blob(db, table, pk, sk)
    if slot["stage"] == FEATURES:
        out, result = judge_features(spark, catalog, spec, slot, run, card, learner)
    else:
        out, result = judge_model(spark, catalog, spec, slot, run, card, learner, s3, bucket)
    out["appReport"] = read_report(s3, bucket, slot["app"], run).get("report", {})
    champion = False
    if "passed" in out:
        vs = {"gapLow": out["gapLow"], "gapHigh": out["gapHigh"], "beats": out["gapLow"] > 0}
        champion, reason = verdict(out, vs, result is not None)
        out |= {"state": "passed" if out["passed"] else "failed", "reason": reason}
    body = (
        card
        | out
        | {
            "champion": champion,
            "judgedAt": stamp,
            "run": run,
            "app": slot["app"],
            "stage": slot["stage"],
        }
    )
    put_blob(db, table, pk, sk, body, stamp)
    if champion and result is not None:
        promote(db, table, s3, bucket, spec, slot, run, result, stamp)
    return body


def score_slot(
    spark: SparkSession,
    catalog: str,
    db: Items,
    table: str,
    s3: Objects,
    spec: Spec,
    slot: dict[str, Any],
    run: str,
    load: Loader,
) -> dict[str, Any]:
    """Scores a new version through a features-app champion: the app's output is checked against
    the same contract as in a judged run, copied beside CEAP's labels, then scored.
    """
    from ceap_jobs.score.outcome import score_outcome

    problems = check_output(
        spark.table(slot_table(run, "feat")), spark.table(slot_table(run, "in"))
    )
    if problems:
        raise ValueError("the app's output breaks the contract: " + "; ".join(problems))
    features, _ = copy_out(spark, catalog, spec, slot["app"], run)
    stamp = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    return score_outcome(spark, catalog, db, table, spec, load, stamp, s3, features)


def promote(
    db: Items,
    table: str,
    s3: Objects,
    bucket: str,
    spec: Spec,
    slot: dict[str, Any],
    run: str,
    result: dict[str, Any],
    stamp: str,
) -> None:
    """The app becomes the stage of the outcome: its model is the champion."""
    if slot["stage"] == FEATURES:
        result = save_run(s3, bucket, spec, run, result | {"mode": "full"})
    pk = f"BRAIN#{spec['dataset']}"
    body = read_blob(db, table, pk, outcome_sk(spec))
    kept = {k: slot[k] for k in ("stage", "app", "config", "rowsPerWorkerSecond") if k in slot}
    body["champion"] = champion_of(result, run, stamp, spec) | {"stage": kept}
    put_blob(db, table, pk, outcome_sk(spec), body, stamp)


__all__ = ["MODEL", "judge_slot", "score_slot"]
