import json
from datetime import date
from typing import Any

from ceap_jobs.blocks.run import BlockError, Context, Result

HYPERPARAMETERS = {
    "objective": "binary:logistic",
    "num_round": "200",
    "max_depth": "4",
    "eta": "0.1",
    "eval_metric": "auc",
    "seed": "7",
    "tree_method": "exact",
    "base_score": "0.5",
}
DEFAULT_K = 100


def rank_of(program: dict[str, Any]) -> dict[str, Any]:
    rank: dict[str, Any] | None = program.get("Rank")
    if not rank or not rank.get("Features") or not rank.get("Label"):
        raise BlockError("a rank recipe names its feature query and its label column")
    return rank


def prefix_of(ctx: Context, program: dict[str, Any]) -> str:
    day = ctx.flow.get("runDay") or date.today().isoformat()
    return f"features/{program['Program']}/{day}"


def run_target(ctx: Context, program: dict[str, Any]) -> Result:
    """Writes the program's labelled feature rows, as the program train workflow's features step
    does, under features/<program>/<run day>/."""
    from ceap_jobs.features.job import FeatureProgram, write_features

    rank = rank_of(program)
    p = FeatureProgram(
        program=program["Program"],
        dataset=program["Dataset"],
        features_sql=rank["Features"],
        pii=frozenset(),
        dataset_label=rank["Label"],
        dataset_version=int(ctx.output_of("data")["data"]["dataVersion"]),
        joins={},
        join_versions={},
        catalog=ctx.args.catalog,
    )
    day = date.fromisoformat(ctx.flow.get("runDay") or date.today().isoformat())
    manifest = write_features(ctx.spark, ctx.s3, ctx.bucket, p, day)
    if manifest.checks.get("state") != "passed":
        raise BlockError(str(manifest.checks.get("reason") or manifest.checks.get("state")))
    rows = manifest.rows
    words = f"Made {rows:,} labelled action rows of program {program['Program']}."
    data = {
        "examples": {"table": prefix_of(ctx, program), "snapshot": None},
        "columns": manifest.columns,
        "checks": manifest.checks,
    }
    return Result(words, data, (rows, rows, 0), ctx.glue_cost())


def run_train(ctx: Context, program: dict[str, Any], learn: Any = None) -> Result:
    """Trains and judges the rank model at budget against the action order, on the feature rows
    the target block wrote; the champion's own scores join a later version."""
    from ceap_jobs.train import job

    rank = rank_of(program)
    prefix = str(ctx.main_input()["data"]["examples"]["table"])
    models = str(ctx.output_of("data")["data"]["modelPath"]).rstrip("/")
    k = int(rank.get("BudgetPerDay") or DEFAULT_K)
    gain = float(rank.get("MinGainAtBudget") or 0.02)
    argv = ["--artifacts_bucket", ctx.bucket, "--prefix", prefix, "--k", str(k)]
    argv += ["--min_gain_at_budget", str(gain), "--model_key", f"{models}/booster.json"]
    argv += [
        "--trees_key",
        f"{models}/trees.json",
        "--hyperparameters",
        json.dumps(HYPERPARAMETERS),
    ]
    try:
        args = argv + ["--code_version", ctx.args.code_version]
        decision = job.run(args, ctx.s3, learn) if learn else job.run(args, ctx.s3)
    except job.TrainError as e:
        raise BlockError(str(e)) from e
    metrics = ctx.read_json(f"{prefix}/metrics.json")
    model = ctx.read_json(f"{prefix}/model.json")
    trust = json.loads(model.get("trust") or "{}")
    measured = {
        "kind": "rank",
        "rank": {
            "k": float(metrics["k"]),
            "valueAtBudget": float(metrics["value_at_budget"]),
            "championValue": float(metrics["champion_value"]),
            "gainAtBudget": float(metrics["gain_at_budget"]),
            "auc": float(metrics["auc"]),
            "calibration": float(trust.get("calibrationAfter") or 0.0),
        },
        "words": decision.reason,
    }
    body = {
        "model": [f"{models}/booster.json", f"{models}/trees.json"],
        "params": HYPERPARAMETERS,
        "measured": measured,
    }
    words = f"Trained the rank model at {k} a day: {decision.reason}."
    return Result(words, body, (0, 2, 0), ctx.glue_cost())
