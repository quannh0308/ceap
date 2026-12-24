import json
from typing import Any

from ceap_jobs.blocks import forecast
from ceap_jobs.blocks.run import BlockError, Context, Result

DRAWS = 1000


def purpose_of(ctx: Context) -> tuple[str, dict[str, Any]]:
    compiled: dict[str, Any] = ctx.output_of("data")["data"]["compiled"]
    purpose = str(compiled["purpose"])
    if purpose == "classify" and compiled.get("brain"):
        return "column", compiled
    if purpose == "classify" and compiled.get("plan"):
        return "event", compiled
    if purpose == "classify":
        raise BlockError("a classify recipe compiles to neither a column label nor an event label")
    return purpose, compiled


def brain_spec(raw: dict[str, Any]) -> dict[str, Any]:
    """The compiled spec as the brain reads it: the Go encoder writes an empty list as null."""
    from ceap_jobs.brain.generic import check_spec

    return check_spec({k: v for k, v in raw.items() if v is not None})


def run_target(ctx: Context) -> Result:
    kind, compiled = purpose_of(ctx)
    if kind == "forecast":
        return forecast.run_target(ctx)
    if kind == "column":
        return column_target(ctx, compiled["brain"])
    if kind == "event":
        from ceap_jobs.blocks import event

        return event.run_target(ctx, compiled)
    if kind == "segment":
        from ceap_jobs.blocks import segment

        return segment.run_target(ctx, compiled["segment"])
    if kind == "rank":
        from ceap_jobs.blocks import rank

        return rank.run_target(ctx, compiled["program"])
    raise BlockError(f"no recipe target code for purpose {kind}")


def run_train(ctx: Context) -> Result:
    kind, compiled = purpose_of(ctx)
    if kind == "forecast":
        return forecast.run_train(ctx)
    if kind == "column":
        return column_train(ctx, brain_spec(compiled["brain"]))
    if kind == "event":
        from ceap_jobs.blocks import event

        out = column_train(ctx, event.train_spec(ctx, compiled))
        practice = event.write_practice_scores(ctx, compiled)
        if practice:
            out.data["practiceScores"] = practice
            out.sentence += f" Scored {practice['rows']:,} orders up to {practice['asOf']}."
        return out
    if kind == "segment":
        from ceap_jobs.blocks import segment

        return segment.run_train(ctx, compiled["segment"])
    if kind == "rank":
        from ceap_jobs.blocks import rank

        return rank.run_train(ctx, compiled["program"])
    raise BlockError(f"no recipe train code for purpose {kind}")


def column_target(ctx: Context, raw_spec: dict[str, Any]) -> Result:
    from pyspark.sql import functions as sf

    from ceap_jobs.blocks import app_features
    from ceap_jobs.brain.generic import write_features
    from ceap_jobs.brain.outcome import TRAIN, check_counts, count_windows, find_cuts, window_of

    spec = brain_spec(raw_spec)
    table, rows = write_features(ctx.spark, ctx.args.catalog, spec)
    app = app_features.app_of(ctx)
    about = app_features.rewrite_with_app(ctx, table, app) if app else None
    feat = ctx.spark.table(table).where("in_population")
    cuts = find_cuts(feat)
    counts = count_windows(feat.withColumn("window", window_of(cuts)))
    refused = check_counts(counts)
    if refused:
        raise BlockError(refused)
    pos = sum(c["positives"] for c in counts.values())
    neg = sum(c["negatives"] for c in counts.values())
    kept = int(feat.where(sf.col("label").isNotNull()).count())
    words = (
        f"Made {kept:,} examples from {spec['entity']['table']}: {pos:,} positives and "
        f"{neg:,} negatives; the train window has {counts[TRAIN]['positives']:,} positives."
    )
    data = {
        "examples": {"table": table, "snapshot": None},
        "positives": pos,
        "negatives": neg,
        "horizonDays": int(spec.get("horizonDays") or 0),
        "cuts": cuts,
        "counts": counts,
    }
    cost = ctx.glue_cost()
    if about:
        data["app"] = about
        words += f" The app {about['app']} added {len(about['columns'])} columns."
        cost += about["costUsd"]
    return Result(words, data, (rows, kept, rows - kept), cost)


def column_train(ctx: Context, spec: dict[str, Any]) -> Result:
    from ceap_jobs.brain.outcome import describe_result, learn, load_xgboost, train_xgboost

    target = ctx.main_input()["data"]
    table = str(target["examples"]["table"])
    cuts = [float(c) for c in target.get("cuts") or []] or None
    result = learn(
        ctx.spark, ctx.args.catalog, spec, "full", train_xgboost, load_xgboost, DRAWS, table, cuts
    )
    if result.get("state") == "refused":
        raise BlockError(str(result["reason"]))
    prefix = str(ctx.output_of("data")["data"]["modelPath"]).rstrip("/")
    raw = result.pop("_model")
    result.pop("_scored", None)
    keys = [ctx.put(f"{prefix}/trees.json", raw)]
    keys.append(ctx.put(f"{prefix}/result.json", json.dumps(result, default=float).encode()))
    judged = result["judge"] | {"drivers": result.get("drivers", [])}
    measured = {"kind": "classify", "judge": judged, "rule": result["rule"]}
    measured["words"] = describe_result(judged)
    train_rows = int(result["sample"]["train"])
    body = {
        "model": keys,
        "params": result["params"],
        "trainWindow": {"before": cuts[0] if cuts else None, "rows": train_rows},
        "calWindow": {"rows": int(result["sample"]["calibration"])},
        "testWindow": {"rows": int(result["testRows"])},
        "measured": measured,
        "features": result["features"],
    }
    words = f"Trained on {train_rows:,} sampled rows; {measured['words']}."
    return Result(words, body, (train_rows, len(keys), 0), ctx.glue_cost())
