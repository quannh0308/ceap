import argparse
import json
import math
from collections.abc import Callable, Sequence
from datetime import UTC, datetime
from typing import Any, Protocol

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.brain.bands import build_bands, chance_per_person, predict_by_band
from ceap_jobs.brain.examples import (
    FEATURES,
    LABELS,
    NAMESPACE,
    TOP_SHARE,
    Plan,
    build_base,
    build_examples,
    build_scoring,
    check_plan,
    example_table,
    read_order_products,
    rule_name,
    score_table,
)
from ceap_jobs.brain.judge import CHAMPION, judge_challenger, rank_drivers
from ceap_jobs.session import Catalog, build_session

MIN_EXAMPLES = 200
MIN_POSITIVES = 20
RULE_VERSION = 2
RETIRED = "retired"
Predict = Callable[[list[list[float]]], Sequence[float]]
Trainer = Callable[[list[list[float]], list[int]], tuple[Predict, dict[str, float]]]


class StateTable(Protocol):
    def put_item(self, **kwargs: Any) -> Any: ...

    def get_item(self, **kwargs: Any) -> Any: ...

    def delete_item(self, **kwargs: Any) -> Any: ...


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


def learn_outcome(
    rows: Sequence[dict[str, Any]], train: Trainer, draws: int = 1000
) -> tuple[dict[str, Any], Predict | None]:
    positives = sum(int(r["label"]) for r in rows)
    out: dict[str, Any] = {"examples": len(rows), "positives": positives}
    if len(rows) < MIN_EXAMPLES or positives < MIN_POSITIVES:
        need = f"need {MIN_EXAMPLES} and {MIN_POSITIVES}"
        reason = f"{len(rows)} examples and {positives} positives; {need}"
        return out | {"state": "no_labels", "reason": reason}, None
    fit = [r for r in rows if r["split"] == "train"]
    test = [r for r in rows if r["split"] == "test"]
    predict, gains = train(to_matrix(fit), [int(r["label"]) for r in fit])
    matrix = to_matrix(test)
    chances = list(predict(matrix))
    labels = [int(r["label"]) for r in test]
    j = judge_challenger(chances, [float(r["rule"] or 0.0) for r in test], labels, draws)
    drivers = rank_drivers(
        gains, FEATURES, LABELS, to_matrix(rows), [int(r["label"]) for r in rows]
    )
    numbers = {"auc": j.auc, "ruleAuc": j.rule_auc, "gapLow": j.gap_low, "liftAtTop": j.lift_at_top}
    numbers = {k: round(v, 4) for k, v in (numbers | {"calibration": j.calibration}).items()}
    return out | numbers | {"state": j.state, "reason": j.reason, "drivers": drivers}, predict


def write_examples(spark: SparkSession, rows: DataFrame, table: str) -> None:
    if spark.catalog.tableExists(table):
        spark.sql(f"DELETE FROM {table}")
        rows.writeTo(table).append()
        return
    rows.writeTo(table).using("iceberg").create()


def replace_table(rows: DataFrame, table: str, key: str) -> None:
    spark = rows.sparkSession
    if not spark.catalog.tableExists(table):
        rows.limit(0).writeTo(table).using("iceberg").partitionedBy(sf.bucket(1, key)).create()
    spark.sql(f"DELETE FROM {table}")
    rows.writeTo(table).append()


def write_scores(
    spark: SparkSession,
    scoring: list[dict[str, Any]],
    chances: Sequence[float],
    version: int,
    table: str,
) -> DataFrame:
    data = [
        (r["entity_key"], float(p), version, bool(r["open"]), bool(r["delivered"]), r["reviewed"])
        for r, p in zip(scoring, chances, strict=True)
    ]
    schema = "entity_key string, chance double, model_version int, open boolean"
    rows = spark.createDataFrame(data, schema + ", delivered boolean, reviewed boolean").cache()
    replace_table(rows.select("entity_key", "chance", "model_version"), table, "entity_key")
    return rows


def summarize_people(scoring: list[dict[str, Any]], chances: Sequence[float]) -> dict[str, Any]:
    pairs = [
        (str(r["person"] or r["entity_key"]), p)
        for r, p in zip(scoring, chances, strict=True)
        if r["delivered"] and not r["reviewed"]
    ]
    people = chance_per_person([a for a, _ in pairs], [b for _, b in pairs])
    mean = sum(people.values()) / len(people) if people else 0.0
    return {"unreviewedPeople": len(people), "personChance": round(mean, 4)}


def choose_chances(
    model: dict[str, Any], predict: Predict | None, scoring: list[dict[str, Any]], outcome: str
) -> list[float]:
    if model["state"] == CHAMPION and predict is not None:
        model["decider"] = "model"
        return list(predict(to_matrix(scoring))) if scoring else []
    model["decider"] = "rule"
    by_band = predict_by_band(model["bands"])
    return by_band([float(r[rule_name(outcome)] or 0.0) for r in scoring])


def summarize_scores(rows: DataFrame) -> dict[str, Any]:
    cut = rows.approxQuantile("chance", [1 - TOP_SHARE], 0.001)
    top = cut[0] if cut else 1.0
    open_rows = rows.where("open")
    watch = open_rows.where(sf.col("chance") >= top)
    unreviewed = rows.where("delivered AND NOT reviewed")
    return {
        "scored": rows.count(),
        "topCut": round(top, 4),
        "open": open_rows.count(),
        "watch": watch.count(),
        "watchChance": round(float(watch.agg(sf.avg("chance")).collect()[0][0] or 0.0), 4),
        "unreviewed": unreviewed.count(),
        "unreviewedChance": round(
            float(unreviewed.agg(sf.avg("chance")).collect()[0][0] or 0.0), 4
        ),
    }


def write_product_risk(rows: DataFrame, products: DataFrame | None, table: str) -> int:
    if products is None:
        return 0
    risk = (
        products.dropDuplicates(["entity_key", "product"])
        .join(rows.where("open").select("entity_key", "chance"), "entity_key")
        .groupBy("product")
        .agg(sf.avg("chance").alias("risk"), sf.count(sf.lit(1)).alias("open_orders"))
    )
    replace_table(risk, table, "product")
    return risk.count()


def learn_one(
    spark: SparkSession,
    ctx: dict[str, Any],
    outcome: dict[str, Any],
    previous: dict[str, Any],
) -> dict[str, Any]:
    dataset, catalog = ctx["dataset"], ctx["catalog"]
    if outcome.get("missing"):
        return {"name": outcome["name"], "state": "no_labels", "examples": 0, "positives": 0} | {
            "reason": f"needs {outcome['missing']}"
        }
    examples = build_examples(ctx["base"], ctx["reviews"], outcome["name"]).cache()
    table = f"{catalog}.{NAMESPACE}.{example_table(dataset, outcome['name'])}"
    write_examples(spark, examples, table)
    found = [r.asDict() for r in examples.collect()]
    learned, predict = learn_outcome(found, ctx["train"], ctx["draws"])
    examples.unpersist()
    model = {"name": outcome["name"]} | learned
    if model["state"] == "no_labels":
        return model
    fit = [r for r in found if r["split"] == "train"]
    rules = [float(r["rule"] or 0.0) for r in fit]
    model["bands"] = build_bands(outcome["name"], rules, [int(r["label"]) for r in fit])
    model["ruleExamples"] = len(fit)
    name = f"{outcome['name']}@{dataset}"
    model = record_version(ctx["db"], ctx["state_table"], name, model, previous, ctx["stamp"])
    chances = choose_chances(model, predict, ctx["scoring"], outcome["name"])
    scores = f"{catalog}.{NAMESPACE}.{score_table(dataset, outcome['name'])}"
    rows = write_scores(spark, ctx["scoring"], chances, model["version"], scores)
    model["scores"] = summarize_scores(rows) | summarize_people(ctx["scoring"], chances)
    model["scores"]["table"] = score_table(dataset, outcome["name"])
    if outcome["name"] == "low-score-risk":
        risk = f"risk_{dataset}_product"
        model["scores"]["products"] = write_product_risk(
            rows, ctx["products"], f"{catalog}.{NAMESPACE}.{risk}"
        )
        model["scores"]["productTable"] = risk
    rows.unpersist()
    return model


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
    pk = {"S": f"MODEL#{name}"}
    version = int(previous.get("version") or 0) + 1
    metrics = {k: model[k] for k in ("auc", "ruleAuc", "gapLow", "liftAtTop", "calibration")}
    body = metrics | {"examples": model["examples"], "positives": model["positives"]}
    item = {
        "pk": pk,
        "sk": {"S": f"VERSION#{version:06d}"},
        "version": {"N": str(version)},
        "status": {"S": model["state"]},
        "trainedAt": {"S": stamp},
        "ruleVersion": {"N": str(RULE_VERSION)},
        "metrics": {"S": json.dumps(body, sort_keys=True)},
        "drivers": {"S": json.dumps(model["drivers"])},
    }
    db.put_item(TableName=table, Item=item)
    champion = settle_champion(db, table, pk, version if model["state"] == CHAMPION else None)
    model["champion"], model["ruleVersion"] = champion, RULE_VERSION
    return model | {"version": version, "trainedAt": stamp}


def settle_champion(
    db: StateTable, table: str, pk: dict[str, str], winner: int | None
) -> int | None:
    pointer_key = {"pk": pk, "sk": {"S": "CHAMPION"}}
    if winner is not None:
        pointer = pointer_key | {"version": {"N": str(winner)}}
        db.put_item(TableName=table, Item=pointer | {"ruleVersion": {"N": str(RULE_VERSION)}})
        return winner
    got = db.get_item(TableName=table, Key=pointer_key).get("Item")
    if not got:
        return None
    old = int(got["version"]["N"])
    if int(got.get("ruleVersion", {}).get("N", "0")) == RULE_VERSION:
        return old
    db.delete_item(TableName=table, Key=pointer_key)
    version_key = {"pk": pk, "sk": {"S": f"VERSION#{old:06d}"}}
    item = db.get_item(TableName=table, Key=version_key).get("Item")
    if item:
        db.put_item(TableName=table, Item=item | {"status": {"S": RETIRED}})
    return None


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
    base, reviews = build_base(spark, args.catalog, plan)
    base = base.cache()
    ctx = {"dataset": plan["dataset"], "catalog": args.catalog, "base": base, "reviews": reviews}
    ctx |= {"train": train, "draws": draws, "db": db, "state_table": args.state_table}
    scoring = [r.asDict() for r in build_scoring(base, reviews).collect()]
    ctx |= {"stamp": stamp, "scoring": scoring}
    ctx["products"] = read_order_products(spark, args.catalog, plan)
    previous = {
        m["name"]: m for m in read_previous(db, args.state_table, plan["dataset"]).get("models", [])
    }
    models = [learn_one(spark, ctx, o, previous.get(o["name"], {})) for o in plan["outcomes"]]
    item = build_state(plan, models, stamp)
    db.put_item(TableName=args.state_table, Item=item)
    result: dict[str, Any] = json.loads(item["body"]["S"])
    return result
