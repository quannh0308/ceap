"""Runs a features app from the recipe job and joins the columns it writes onto the feature rows.

The recipe job reads the lake, so it writes the app's copy: the number features of each row
under a key hashed with a salt that never leaves this job, and no label. It then starts the
block app job, which runs the pinned bundle under the block role, and reads what the app wrote.
The contract check runs here; the leak check and the later-window judge run on the joined
columns as they run on CEAP's own.
"""

import json
import math
import os
import re
import time
from typing import Any

from ceap_jobs.blocks.run import DPU_USD_HOUR, BlockError, Context

PREFIX = "r_app_"
MAX_ROWS = 1_500_000
MAX_COLUMNS = 20
FLOOR_SECONDS = 60
QUEUE_SECONDS = 1200
POLL_SECONDS = 15
NAME = re.compile(r"^[a-z][a-z0-9_]{0,39}$")
ARM_COLUMNS = {"arm", "holdout", "control", "held"}
COPY_PREFIXES = ("r_", "c_", "t_", "h_")
DONE = {"SUCCEEDED", "FAILED", "STOPPED", "TIMEOUT", "ERROR", "EXPIRED"}


def app_of(ctx: Context) -> dict[str, Any] | None:
    """The features app of this run, named by an experiment's setup or by the features block."""
    if ctx.block == "trial":
        app: dict[str, Any] | None = ctx.main_input()["data"].get("app")
    else:
        app = ctx.output_of("features")["data"].get("app")
    return app if app and app.get("block") == "features" else None


def copy_columns(columns: list[str]) -> list[str]:
    """The number features an app reads: no key, label, raw category text or app column."""
    return [c for c in columns if c.startswith(COPY_PREFIXES) and not c.startswith(PREFIX)]


def check_value(i: int, col: str, v: Any) -> float | None:
    if col in ARM_COLUMNS:
        raise BlockError(
            f"a features app's output has no {col} column; CEAP's arm step picks who is held out"
        )
    if not NAME.match(col):
        raise BlockError(
            f"row {i}: the column name {col!r} is not lower-case letters, digits and _"
        )
    if v is None:
        return None
    if isinstance(v, bool) or not isinstance(v, int | float) or not math.isfinite(v):
        raise BlockError(f"row {i}: {col} must be a number")
    return float(v)


def check_rows(rows: Any, known: set[str]) -> tuple[dict[str, dict[str, float | None]], list[str]]:
    """The features contract check: rows of a unit of the input, at most one each, with up to 20
    columns of plain names whose values are numbers or empty; an arm column fails the check."""
    if not isinstance(rows, list):
        raise BlockError("the features app returned no list of rows")
    out: dict[str, dict[str, float | None]] = {}
    columns: dict[str, None] = {}
    for i, row in enumerate(rows, 1):
        key = row.get("unitKey") if isinstance(row, dict) else None
        if key not in known:
            raise BlockError(f"row {i} names a unit that is not in the input")
        if key in out:
            raise BlockError(f"row {i} writes features for a unit twice")
        out[str(key)] = {c: check_value(i, c, v) for c, v in row.items() if c != "unitKey"}
        columns |= dict.fromkeys(out[str(key)])
    if not columns:
        raise BlockError("the features app wrote no column")
    if len(columns) > MAX_COLUMNS:
        raise BlockError(
            f"the features app wrote {len(columns)} columns; it may add at most {MAX_COLUMNS}"
        )
    return out, list(columns)


def estimate_seconds(rows: int, rate: int) -> int:
    return FLOOR_SECONDS + math.ceil(rows / (2 * max(rate, 1)))


def run_app_job(glue: Any, job: str, args: dict[str, str], limit: float) -> dict[str, Any]:
    """Starts the block app job and waits for it; a queued start waits in the job's queue."""
    run_id = glue.start_job_run(JobName=job, Arguments=args)["JobRunId"]
    ends = time.time() + limit
    while True:
        run: dict[str, Any] = glue.get_job_run(JobName=job, RunId=run_id)["JobRun"]
        if run["JobRunState"] in DONE:
            return run
        if time.time() > ends:
            glue.batch_stop_job_run(JobName=job, JobRunIds=[run_id])
            raise BlockError(f"the features app ran past {int(limit)} s and was stopped")
        time.sleep(POLL_SECONDS)


def write_copy(ctx: Context, df: Any, columns: list[str], salt: str, key: str) -> Any:
    from pyspark.sql import functions as sf

    hashed = sf.substring(
        sf.sha2(sf.concat(sf.lit(salt), sf.col("entity_key").cast("string")), 256), 1, 24
    )
    keyed = df.select(
        hashed.alias("unitKey"), "entity_key", *(sf.col(c).cast("double").alias(c) for c in columns)
    )
    pdf = keyed.drop("entity_key").toPandas()
    units = [
        {k: (None if isinstance(v, float) and math.isnan(v) else v) for k, v in r.items()}
        for r in pdf.to_dict("records")
    ]
    body = {"recipeId": ctx.flow["recipeId"], "purpose": "", "settings": {}, "units": units}
    ctx.put(key, json.dumps(body, default=float).encode())
    return keyed.select("unitKey", "entity_key"), {u["unitKey"] for u in units}


def glue_client() -> Any:
    import boto3

    return boto3.client("glue")


def add_app_columns(ctx: Context, df: Any, app: dict[str, Any]) -> tuple[Any, dict[str, Any]]:
    """The rows with the app's columns joined on as r_app_<name>, and what the app run did."""
    from pyspark.sql import functions as sf

    rows = df.dropDuplicates(["entity_key"])
    n = int(rows.count())
    if n > MAX_ROWS:
        raise BlockError(f"a features app reads at most {MAX_ROWS:,} rows; this table holds {n:,}")
    columns = copy_columns(df.columns)
    block = ctx.block
    in_key = f"block-in/{ctx.flow['runId']}/{block}/in.json"
    out_key = f"block-out/{ctx.flow['runId']}/{block}/out.json"
    keys, known = write_copy(ctx, rows, columns, os.urandom(16).hex(), in_key)
    seconds = 2 * estimate_seconds(n, int(app.get("rowsPerWorkerSecond") or 0))
    job = ctx.args.block_app_job
    args = {
        "--app": str(app["app"]), "--sha256": str(app["sha256"]), "--entry": str(app["entry"]),
        "--block": "features", "--in_key": in_key, "--out_key": out_key, "--seconds": str(seconds),
    }  # fmt: skip
    run = run_app_job(glue_client(), job, args, seconds + QUEUE_SECONDS)
    out = ctx.read_json(out_key)
    if out.get("error"):
        raise BlockError(
            f"the app {app['app']} raised an error; the job's logs have it", str(out["error"])
        )
    if run["JobRunState"] != "SUCCEEDED":
        raise BlockError(
            "the block app job did not succeed; the job's logs have the reason",
            f"{run['JobRunState']}: {run.get('ErrorMessage', '')}",
        )
    by_key, names = check_rows(out.get("rows"), known)
    import pandas as pd

    records = pd.DataFrame(
        [{"unitKey": k, **{f"{PREFIX}{c}": v.get(c) for c in names}} for k, v in by_key.items()],
        columns=["unitKey", *(PREFIX + c for c in names)],
    ).astype({PREFIX + c: "float64" for c in names})
    schema = "unitKey string, " + ", ".join(f"{PREFIX}{c} double" for c in names)
    added = ctx.spark.createDataFrame(records, schema).join(keys, "unitKey").drop("unitKey")
    joined = df.join(added, "entity_key", "left")
    dpu = float(run.get("DPUSeconds") or 2 * float(run.get("ExecutionTime") or 0))
    about = {
        "app": app["app"], "sha256": app["sha256"], "columns": [PREFIX + c for c in names],
        "rows": n, "rowsWritten": len(by_key), "seconds": out.get("seconds"),
        "costUsd": round(dpu * DPU_USD_HOUR / 3600, 4), "report": out.get("report") or {},
        "note": "What the app says about itself is shown and never used.",
    }  # fmt: skip
    return joined.select(*df.columns, *(sf.col(PREFIX + c) for c in names)), about


def rewrite_with_app(ctx: Context, table: str, app: dict[str, Any]) -> dict[str, Any]:
    """Writes the feature table again with the app's columns, so learn reads them as its own."""
    joined, about = add_app_columns(ctx, ctx.spark.table(table), app)
    joined.localCheckpoint().writeTo(table).using("iceberg").createOrReplace()
    return about
