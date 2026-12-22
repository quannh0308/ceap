from typing import Any

from ceap_jobs.blocks.run import BlockError, Context, Result

RULE_COLUMN = "rule_given"


def plan_of(compiled: dict[str, Any], origin: str) -> dict[str, Any]:
    from ceap_jobs.brain.examples import check_plan
    from ceap_jobs.brain.goal import GOAL_PREFIX

    plan = {k: v for k, v in compiled["plan"].items() if v is not None}
    outcome = dict(plan["outcomes"][0])
    if outcome.get("custom") and not outcome["name"].startswith(GOAL_PREFIX):
        outcome["name"] = GOAL_PREFIX + outcome["name"]
    plan["outcomes"] = [outcome]
    if origin:
        plan["replay"] = {"version": int(plan["orders"]["version"]), "cut": origin}
    return check_plan(plan)


def spec_of(outcome: dict[str, Any]) -> dict[str, Any]:
    from ceap_jobs.brain.examples import RULE_NAMES
    from ceap_jobs.brain.goal import GOAL_RULE, is_goal

    words = GOAL_RULE if is_goal(outcome["name"]) else RULE_NAMES[outcome["name"]]
    return {
        "name": outcome["name"],
        "categories": [],
        "leakage": [],
        "rule": {"kind": "given", "words": words},
    }


def example_table(ctx: Context, dataset: str) -> str:
    """The order examples sit beside the dataset as a feature table, as a column label's do."""
    from ceap_jobs.brain.generic import feature_table

    return feature_table(ctx.args.catalog, {"dataset": dataset, "name": ctx.flow["recipeId"]})


def run_target(ctx: Context, compiled: dict[str, Any]) -> Result:
    from pyspark.sql import functions as sf

    from ceap_jobs.brain.examples import (
        FEATURES,
        REPURCHASE_DAYS,
        build_base,
        build_examples,
        label_goal_examples,
    )
    from ceap_jobs.brain.goal import is_goal
    from ceap_jobs.brain.outcome import TRAIN, check_counts, count_windows, find_cuts, window_of

    plan = plan_of(compiled, str(ctx.flow.get("origin") or ""))
    outcome = plan["outcomes"][0]
    base, reviews = build_base(ctx.spark, ctx.args.catalog, plan)
    buyer = outcome["name"] == "repurchase" or is_goal(outcome["name"])
    if buyer:
        base = base.where(sf.col("person").isNotNull())
    labelled = None
    if is_goal(outcome["name"]):
        labelled = label_goal_examples(ctx.spark, ctx.args.catalog, base, outcome)
    custom = outcome.get("custom") or {}
    days = int(custom.get("horizonDays") or outcome.get("horizonDays") or REPURCHASE_DAYS)
    examples = build_examples(base, reviews, outcome["name"], labelled, days).select(
        "entity_key",
        sf.unix_timestamp("label_time").cast("double").alias("label_time"),
        "label",
        sf.lit(True).alias("in_population"),
        sf.col("rule").alias(RULE_COLUMN),
        *(sf.col(f).alias(f"r_{f}") for f in FEATURES),
    )
    from ceap_jobs.blocks import app_features

    app = app_features.app_of(ctx)
    about = None
    if app:
        examples, about = app_features.add_app_columns(ctx, examples, app)
    table = example_table(ctx, plan["orders"]["dataset"])
    examples.writeTo(table).using("iceberg").createOrReplace()
    feat = ctx.spark.table(table)
    cuts = find_cuts(feat)
    counts = count_windows(feat.withColumn("window", window_of(cuts)))
    refused = check_counts(counts)
    if refused:
        raise BlockError(refused)
    pos = sum(c["positives"] for c in counts.values())
    neg = sum(c["negatives"] for c in counts.values())
    orders = plan["orders"]["dataset"]
    horizon = f" with a {days}-day horizon" if buyer else ""
    words = (
        f"Made {pos + neg:,} order examples from {orders}{horizon}: "
        f"{pos:,} positives and {neg:,} negatives; the train window has "
        f"{counts[TRAIN]['positives']:,} positives."
    )
    data = {
        "examples": {"table": table, "snapshot": None},
        "positives": pos,
        "negatives": neg,
        "horizonDays": days if buyer else 0,
        "cuts": cuts,
        "counts": counts,
        "outcome": outcome["name"],
    }
    cost = ctx.glue_cost()
    if about:
        data["app"] = about
        words += f" The app {about['app']} added {len(about['columns'])} columns."
        cost += about["costUsd"]
    return Result(words, data, (pos + neg, pos + neg, 0), cost)


def train_spec(ctx: Context, compiled: dict[str, Any]) -> dict[str, Any]:
    plan = plan_of(compiled, str(ctx.flow.get("origin") or ""))
    return spec_of(plan["outcomes"][0])


def practice_table(dataset: str, recipe_id: str) -> str:
    return f"score_{dataset}_recipe_{recipe_id.replace('-', '_')}"


def write_practice_scores(ctx: Context, compiled: dict[str, Any]) -> dict[str, Any] | None:
    """A practice train run on a past as-of day scores every order up to that day with the model
    it just trained, so the score block picks from this recipe's own model. A model that reads a
    features app's columns writes none here: the score block then reads the outcome table."""
    from pyspark.sql import functions as sf

    from ceap_jobs.brain.examples import FEATURES, build_base, build_scoring
    from ceap_jobs.brain.generic import NAMESPACE
    from ceap_jobs.brain.outcome import load_xgboost, score_rows

    origin = str(ctx.flow.get("origin") or "")
    if not origin or ctx.flow.get("mode") != "practice":
        return None
    plan = plan_of(compiled, origin)
    prefix = str(ctx.output_of("data")["data"]["modelPath"]).rstrip("/")
    result = ctx.read_json(f"{prefix}/result.json")
    raw: bytes = ctx.s3.get_object(Bucket=ctx.bucket, Key=f"{prefix}/trees.json")["Body"].read()
    names = [str(n) for n in result["features"]]
    base, reviews = build_base(ctx.spark, ctx.args.catalog, plan)
    rows = build_scoring(base.where(sf.col("person").isNotNull()), reviews)
    rows = rows.select("entity_key", *(sf.col(f).alias(f"r_{f}") for f in FEATURES))
    if any(n not in rows.columns for n in names):
        return None
    scored = score_rows(
        rows.select("entity_key", *names), names, raw, result["calibrator"], load_xgboost
    )
    model = int(ctx.output_of("data")["data"]["newModel"])
    out = scored.select(
        sf.col("entity_key").cast("string").alias("entity_key"),
        "chance",
        sf.lit(model).cast("int").alias("model_version"),
    )
    dataset = str(plan["orders"]["dataset"])
    table = practice_table(dataset, str(ctx.flow["recipeId"]))
    target = f"{ctx.args.catalog}.{NAMESPACE}.{table}"
    if ctx.spark.catalog.tableExists(target):
        out.writeTo(target).overwritePartitions()
    else:
        out.writeTo(target).using("iceberg").partitionedBy(sf.col("model_version")).create()
    return {"table": table, "modelVersion": model, "rows": int(out.count()), "asOf": origin}
