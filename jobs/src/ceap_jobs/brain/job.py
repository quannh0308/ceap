import argparse
import json
import math
from collections.abc import Callable, Sequence
from datetime import UTC, datetime
from typing import Any, Protocol

from pyspark.sql import DataFrame, SparkSession

from ceap_jobs.brain.examples import (
    FEATURES,
    LABELS,
    NAMESPACE,
    Plan,
    build_base,
    build_examples,
    check_plan,
    example_table,
)
from ceap_jobs.brain.judge import CHAMPION, judge_challenger, rank_drivers
from ceap_jobs.session import Catalog, build_session

MIN_EXAMPLES = 200
MIN_POSITIVES = 20
Predict = Callable[[list[list[float]]], Sequence[float]]
Trainer = Callable[[list[list[float]], list[int]], tuple[Predict, dict[str, float]]]


class StateTable(Protocol):
    def put_item(self, **kwargs: Any) -> Any: ...

    def get_item(self, **kwargs: Any) -> Any: ...


def train_xgboost(x: list[list[float]], y: list[int]) -> tuple[Predict, dict[str, float]]:
    import xgboost  # type: ignore[import-not-found]

    names = list(FEATURES)
    params = {"objective": "binary:logistic", "max_depth": 4, "eta": 0.1, "subsample": 0.8}
    params |= {"colsample_bytree": 0.8, "min_child_weight": 5, "seed": 7}
    booster = xgboost.train(params, xgboost.DMatrix(x, label=y, feature_names=names), 200)

    def predict(rows: list[list[float]]) -> Sequence[float]:
        return [float(v) for v in booster.predict(xgboost.DMatrix(rows, feature_names=names))]

    return predict, dict(booster.get_score(importance_type="total_gain"))


def to_matrix(rows: Sequence[dict[str, Any]]) -> list[list[float]]:
    return [[clean(r[f]) for f in FEATURES] for r in rows]


def clean(v: Any) -> float:
    return math.nan if v is None else float(v)


def fill(row: list[float]) -> list[float]:
    return [0.0 if math.isnan(v) else v for v in row]


def learn_outcome(
    rows: Sequence[dict[str, Any]], train: Trainer, draws: int = 1000
) -> dict[str, Any]:
    positives = sum(int(r["label"]) for r in rows)
    out: dict[str, Any] = {"examples": len(rows), "positives": positives}
    if len(rows) < MIN_EXAMPLES or positives < MIN_POSITIVES:
        need = f"need {MIN_EXAMPLES} and {MIN_POSITIVES}"
        reason = f"{len(rows)} examples and {positives} positives; {need}"
        return out | {"state": "no_labels", "reason": reason}
    fit = [r for r in rows if r["split"] == "train"]
    test = [r for r in rows if r["split"] == "test"]
    predict, gains = train(to_matrix(fit), [int(r["label"]) for r in fit])
    matrix = to_matrix(test)
    chances = list(predict(matrix))
    labels = [int(r["label"]) for r in test]
    j = judge_challenger(chances, [float(r["rule"] or 0.0) for r in test], labels, draws)
    drivers = rank_drivers(gains, FEATURES, LABELS, predict, [fill(m) for m in matrix])
    numbers = {"auc": j.auc, "ruleAuc": j.rule_auc, "gapLow": j.gap_low, "liftAtTop": j.lift_at_top}
    numbers = {k: round(v, 4) for k, v in (numbers | {"calibration": j.calibration}).items()}
    return out | numbers | {"state": j.state, "reason": j.reason, "drivers": drivers}


def write_examples(spark: SparkSession, rows: DataFrame, table: str) -> None:
    if spark.catalog.tableExists(table):
        spark.sql(f"DELETE FROM {table}")
        rows.writeTo(table).append()
        return
    rows.writeTo(table).using("iceberg").create()


def read_previous(db: StateTable, table: str, dataset: str) -> dict[str, Any]:
    got = db.get_item(TableName=table, Key={"pk": {"S": f"BRAIN#{dataset}"}, "sk": {"S": "LATEST"}})
    item = got.get("Item")
    return json.loads(item["body"]["S"]) if item else {}


def record_version(
    db: StateTable,
    table: str,
    name: str,
    model: dict[str, Any],
    previous: dict[str, Any],
    stamp: str,
) -> dict[str, Any]:
    version = int(previous.get("version") or 0) + 1
    metrics = {k: model[k] for k in ("auc", "ruleAuc", "gapLow", "liftAtTop", "calibration")}
    body = metrics | {"examples": model["examples"], "positives": model["positives"]}
    item = {
        "pk": {"S": f"MODEL#{name}"},
        "sk": {"S": f"VERSION#{version:06d}"},
        "version": {"N": str(version)},
        "status": {"S": model["state"]},
        "trainedAt": {"S": stamp},
        "metrics": {"S": json.dumps(body, sort_keys=True)},
        "drivers": {"S": json.dumps(model["drivers"])},
    }
    db.put_item(TableName=table, Item=item)
    if model["state"] == CHAMPION:
        pointer = {
            "pk": {"S": f"MODEL#{name}"},
            "sk": {"S": "CHAMPION"},
            "version": {"N": str(version)},
        }
        db.put_item(TableName=table, Item=pointer)
    elif previous.get("champion"):
        model["reason"] += f"; keeps champion version {previous['champion']}"
    model["champion"] = version if model["state"] == CHAMPION else previous.get("champion")
    return model | {"version": version, "trainedAt": stamp}


def build_state(plan: Plan, models: list[dict[str, Any]], stamp: str) -> dict[str, Any]:
    versions = {
        t["dataset"]: int(t["version"])
        for t in (plan.get(p) for p in ("orders", "reviews", "people", "lines", "products"))
        if t
    }
    body = {"status": "ready", "versions": versions, "learnedAt": stamp, "models": models}
    return {
        "pk": {"S": f"BRAIN#{plan['dataset']}"},
        "sk": {"S": "LATEST"},
        "body": {"S": json.dumps(body, sort_keys=True)},
        "at": {"S": stamp},
    }


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-brain")
    parser.add_argument("--plan", type=lambda v: check_plan(json.loads(v)), required=True)
    parser.add_argument("--state_table", required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    args, _ = parser.parse_known_args(argv)
    return args


def run(
    argv: list[str],
    db: StateTable,
    spark: SparkSession | None = None,
    train: Trainer = train_xgboost,
    draws: int = 1000,
) -> dict[str, Any]:
    args = parse_args(argv)
    plan: Plan = args.plan
    spark = spark or build_session(
        "ceap-brain", Catalog(args.catalog, args.catalog_id, args.warehouse)
    )
    stamp = datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")
    previous = {
        m["name"]: m for m in read_previous(db, args.state_table, plan["dataset"]).get("models", [])
    }
    base, reviews = build_base(spark, args.catalog, plan)
    base = base.cache()
    models = []
    for o in plan["outcomes"]:
        if o.get("missing"):
            models.append(
                {
                    "name": o["name"],
                    "state": "no_labels",
                    "reason": f"needs {o['missing']}",
                    "examples": 0,
                    "positives": 0,
                }
            )
            continue
        examples = build_examples(base, reviews, o["name"]).cache()
        write_examples(
            spark,
            examples,
            f"{args.catalog}.{NAMESPACE}.{example_table(plan['dataset'], o['name'])}",
        )
        model = {"name": o["name"]} | learn_outcome(
            [r.asDict() for r in examples.collect()], train, draws
        )
        if model["state"] != "no_labels":
            name = f"{o['name']}@{plan['dataset']}"
            model = record_version(
                db, args.state_table, name, model, previous.get(o["name"], {}), stamp
            )
        models.append(model)
        examples.unpersist()
    item = build_state(plan, models, stamp)
    db.put_item(TableName=args.state_table, Item=item)
    result: dict[str, Any] = json.loads(item["body"]["S"])
    return result
