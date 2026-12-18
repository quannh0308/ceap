"""Runs a stage app under the slot role: it reads its run's slot input and writes its own output.

The launcher holds no right the app does not: both run in one Glue job under the slot role, in a
subnet with no internet. A features app runs once on the full input and once on each cut input.
A model app gets its examples and the test window; it returns a scores frame or a trees.json model.
"""

import importlib.util
import io
import json
import time
import zipfile
from collections.abc import Callable
from pathlib import Path
from types import ModuleType
from typing import Any, Protocol

from pyspark.sql import DataFrame, SparkSession

from ceap_jobs.slot.names import (
    FEATURES,
    KEYS,
    MODEL,
    SCORE,
    input_parts,
    models_prefix,
    output_part,
    slot_table,
)

APP_DIR = Path("/tmp/ceap-slot-app")
LABELS = ("label", "weight", "window")


class Objects(Protocol):
    def get_object(self, **kwargs: Any) -> Any: ...

    def put_object(self, **kwargs: Any) -> Any: ...


def unpack(s3: Objects, uri: str, into: Path) -> Path:
    bucket, key = uri.removeprefix("s3://").split("/", 1)
    raw = s3.get_object(Bucket=bucket, Key=key)["Body"].read()
    into.mkdir(parents=True, exist_ok=True)
    with zipfile.ZipFile(io.BytesIO(raw)) as z:
        for name in z.namelist():
            target = (into / name).resolve()
            if not target.is_relative_to(into.resolve()):
                raise ValueError(f"the app archive has a path outside its folder: {name}")
        z.extractall(into)
    return into


def load_entry(folder: Path, entry: str) -> ModuleType:
    path = (folder / entry).resolve()
    if not path.is_relative_to(folder.resolve()) or not path.is_file():
        raise ValueError(f"the app has no entry {entry}")
    spec = importlib.util.spec_from_file_location(f"slot_app_{path.stem}", path)
    if spec is None or spec.loader is None:
        raise ValueError(f"cannot load {entry}")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def run_features(
    spark: SparkSession,
    run: str,
    build: Callable[..., Any],
    ctx: dict[str, Any],
    parts: list[str],
) -> dict[str, Any]:
    out = {}
    for part in parts:
        started = time.time()
        rows = spark.table(slot_table(run, part))
        result = build(spark, rows, ctx)
        if not isinstance(result, DataFrame):
            raise TypeError("a features app must return a Spark DataFrame")
        target = slot_table(run, output_part(part))
        result.writeTo(target).using("iceberg").createOrReplace()
        out[part] = {
            "rows": spark.table(target).count(),
            "seconds": round(time.time() - started, 1),
        }
    return out


def run_model(
    spark: SparkSession,
    run: str,
    fit_and_score: Callable[..., Any],
    ctx: dict[str, Any],
) -> dict[str, Any]:
    fit = spark.table(slot_table(run, "fit"))
    test = spark.table(slot_table(run, "test"))
    ctx["features"] = [c for c in fit.columns if c not in (*KEYS, *LABELS)]
    started = time.time()
    result = fit_and_score(spark, fit, test, ctx)
    if isinstance(result, bytes):
        ctx["trees"] = result
        return {"output": "trees", "seconds": round(time.time() - started, 1)}
    if not isinstance(result, DataFrame):
        raise TypeError("a model app must return a scores DataFrame or trees.json bytes")
    target = slot_table(run, "scores")
    result.writeTo(target).using("iceberg").createOrReplace()
    return {
        "output": "scores",
        "rows": spark.table(target).count(),
        "seconds": round(time.time() - started, 1),
    }


def launch(
    spark: SparkSession, s3: Objects, args: dict[str, Any], folder: Path = APP_DIR
) -> dict[str, Any]:
    app, run, stage = args["app"], args["run"], args["stage"]
    module = load_entry(unpack(s3, args["app_code"], folder / app), args["entry"])
    ctx: dict[str, Any] = {
        "config": json.loads(args.get("config") or "{}"),
        "probe": json.loads(args.get("probe") or "{}"),
        "report": {},
    }
    if stage == MODEL:
        runs = run_model(spark, run, module.fit_and_score, ctx)
    else:
        parts = ["in"] if args.get("mode") == SCORE else input_parts(FEATURES)
        runs = run_features(spark, run, module.build, ctx, parts)
    prefix = models_prefix(app, run)
    bucket = args["artifacts_bucket"]
    if "trees" in ctx:
        s3.put_object(Bucket=bucket, Key=f"{prefix}/trees.json", Body=ctx.pop("trees"))
        s3.put_object(
            Bucket=bucket, Key=f"{prefix}/features.json", Body=json.dumps(ctx["features"]).encode()
        )
    report = {"app": app, "stage": stage, "runs": runs, "report": ctx["report"]}
    s3.put_object(
        Bucket=bucket, Key=f"{prefix}/report.json", Body=json.dumps(report, default=str).encode()
    )
    return report


def parse_args(argv: list[str]) -> dict[str, Any]:
    import argparse

    parser = argparse.ArgumentParser(prog="ceap-slot")
    for name in ("--app", "--run", "--stage", "--app_code", "--entry", "--artifacts_bucket"):
        parser.add_argument(name, required=True)
    for name in (
        "--config",
        "--probe",
        "--mode",
        "--catalog_id",
        "--slot_catalog_id",
        "--warehouse",
    ):
        parser.add_argument(name, default="")
    parser.add_argument("--catalog", default="s3tablescatalog")
    args, _ = parser.parse_known_args(argv)
    return vars(args)


def main(argv: list[str], s3: Objects) -> dict[str, Any]:
    from ceap_jobs.session import Catalog, build_session
    from ceap_jobs.slot.names import SLOT_CATALOG

    args = parse_args(argv)
    warehouse = args["warehouse"] or None
    spark = build_session(
        "ceap-slot",
        Catalog(SLOT_CATALOG, args["slot_catalog_id"] or None, warehouse),
        Catalog(args["catalog"], args["catalog_id"] or None, warehouse),
    )
    spark.conf.set("spark.sql.execution.arrow.pyspark.enabled", "true")
    return launch(spark, s3, args)
