import argparse
import json
import math
from collections.abc import Callable, Sequence
from datetime import UTC, datetime, timedelta
from typing import Any, Protocol

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs import audit
from ceap_jobs.brain.bands import build_bands, chance_per_person, predict_by_band
from ceap_jobs.brain.examples import (
    CALIBRATION_SHARE,
    FEATURE_NAMES,
    FEATURES,
    LABEL_DEFINITIONS,
    NAMESPACE,
    OPEN_DAYS,
    RULE_NAMES,
    SPLIT_RULE,
    TOP_SHARE,
    Plan,
    build_base,
    build_examples,
    build_scoring,
    check_plan,
    example_table,
    label_goal_examples,
    read_order_products,
    rule_name,
    score_table,
)
from ceap_jobs.brain.goal import GOAL_RULE, define_goal, is_goal
from ceap_jobs.brain.judge import (
    CHAMPION,
    MAX_CALIBRATION,
    MIN_LIFT,
    judge_challenger,
    measure_calibration,
    rank_drivers,
)
from ceap_jobs.monitor import drift
from ceap_jobs.monitor.kinds import KINDS
from ceap_jobs.monitor.store import ModelStore, model_key, read_ref, ref_item, write_prev
from ceap_jobs.remedy import retrain
from ceap_jobs.session import Catalog, build_session
from ceap_jobs.trust.calibrate import (
    apply_calibration,
    build_reliability,
    fit_calibration,
    measure_brier,
)
from ceap_jobs.trust.checks import FAILED, Maturity, Split, check_labels
from ceap_jobs.trust.recipe import (
    Recipe,
    compact,
    describe_rows,
    list_code_versions,
    read_snapshot,
    stamp,
    weigh_classes,
)

MIN_EXAMPLES = 200
MIN_POSITIVES = 20
RULE_VERSION = 2
RETIRED = "retired"
ROOT_UNIT = "u_root"
Predict = Callable[[list[list[float]]], Sequence[float]]
Trainer = Callable[[list[list[float]], list[int], dict[str, Any]], tuple[Predict, dict[str, float]]]


class StateTable(Protocol):
    def put_item(self, **kwargs: Any) -> Any: ...

    def transact_write_items(self, **kwargs: Any) -> Any: ...

    def get_item(self, **kwargs: Any) -> Any: ...

    def delete_item(self, **kwargs: Any) -> Any: ...


HYPERPARAMETERS: dict[str, Any] = {
    "objective": "binary:logistic",
    "max_depth": 4,
    "eta": 0.1,
    "subsample": 0.8,
    "colsample_bytree": 0.8,
    "min_child_weight": 5,
    "seed": 7,
    "num_round": 200,
}


class Booster:
    def __init__(self, booster: Any) -> None:
        self.booster = booster

    def __call__(self, rows: list[list[float]]) -> Sequence[float]:
        import xgboost  # type: ignore[import-not-found]

        matrix = xgboost.DMatrix(rows, feature_names=list(FEATURES))
        return [float(v) for v in self.booster.predict(matrix)]

    def save(self) -> bytes:
        return bytes(self.booster.save_raw("json"))


def load_booster(raw: bytes) -> Booster:
    import xgboost

    booster = xgboost.Booster()
    booster.load_model(bytearray(raw))
    return Booster(booster)


class Calibrated:
    def __init__(self, predict: Predict, calibrator: dict[str, Any]) -> None:
        self.predict, self.calibrator = predict, calibrator

    def __call__(self, rows: list[list[float]]) -> Sequence[float]:
        return apply_calibration(self.calibrator, list(self.predict(rows)))

    def save(self) -> bytes | None:
        save = getattr(self.predict, "save", None)
        return save() if save else None


def train_xgboost(
    x: list[list[float]], y: list[int], params: dict[str, Any]
) -> tuple[Predict, dict[str, float]]:
    import xgboost

    settings = {k: v for k, v in params.items() if k != "num_round"}
    matrix = xgboost.DMatrix(x, label=y, feature_names=list(FEATURES))
    booster = xgboost.train(settings, matrix, int(params["num_round"]))
    return Booster(booster), dict(booster.get_score(importance_type="total_gain"))


def to_matrix(rows: Sequence[dict[str, Any]]) -> list[list[float]]:
    return [[clean(r[f]) for f in FEATURES] for r in rows]


def clean(v: Any) -> float:
    return math.nan if v is None else float(v)


def labels_of(rows: Sequence[dict[str, Any]]) -> list[int]:
    return [int(r["label"]) for r in rows]


def split_examples(rows: Sequence[dict[str, Any]]) -> dict[str, list[dict[str, Any]]]:
    ordered = sorted(rows, key=lambda r: (r["label_time"], str(r["entity_key"])))
    train = [r for r in ordered if r["split"] == "train"]
    cut = len(train) - max(1, int(len(train) * CALIBRATION_SHARE))
    test = [r for r in ordered if r["split"] == "test"]
    return {"train": train, "fit": train[:cut], "calibration": train[cut:], "test": test}


def check_examples(parts: dict[str, list[dict[str, Any]]], outcome: str, data_end: Any) -> Any:
    train, test = parts["train"], parts["test"]
    columns = {f: [clean(r[f]) for r in train] for f in FEATURES}
    horizon = LABEL_DEFINITIONS.get(outcome, {}).get("horizonDays")
    maturity = None
    if horizon and data_end is not None:
        maturity = Maturity([r["label_time"] for r in [*train, *test]], data_end, horizon)
    return check_labels(
        Split(labels_of(train), [str(r["entity_key"]) for r in train]),
        Split(labels_of(test), [str(r["entity_key"]) for r in test]),
        columns,
        maturity,
    )


def describe_split(parts: dict[str, list[dict[str, Any]]]) -> dict[str, Any]:
    test = parts["test"]
    return compact(
        {
            "rule": SPLIT_RULE,
            "cutoff": stamp(test[0]["label_time"]) if test else None,
            "train": describe_rows([r["label_time"] for r in parts["fit"]]),
            "calibration": describe_rows([r["label_time"] for r in parts["calibration"]]),
            "test": describe_rows([r["label_time"] for r in test]),
        }
    )


def write_recipe(outcome: str, params: dict[str, Any], weight: float, draws: int) -> Recipe:
    return {
        "path": "brain",
        "features": list(FEATURES),
        "label": LABEL_DEFINITIONS.get(outcome, {}),
        "hyperparameters": params,
        "seed": params.get("seed"),
        "classWeight": {"scalePosWeight": weight},
        "rule": {"name": RULE_NAMES.get(outcome, outcome), "version": RULE_VERSION},
        "judge": {
            "measure": "liftAtTop",
            "minLiftAtTop": MIN_LIFT,
            "minGapLow": 0.0,
            "maxCalibration": MAX_CALIBRATION,
            "draws": draws,
        },
    }


def learn_outcome(
    rows: Sequence[dict[str, Any]],
    train: Trainer,
    draws: int = 1000,
    outcome: str = "",
    data_end: Any = None,
    params: dict[str, Any] | None = None,
) -> tuple[dict[str, Any], Predict | None]:
    positives = sum(int(r["label"]) for r in rows)
    out: dict[str, Any] = {"examples": len(rows), "positives": positives}
    if len(rows) < MIN_EXAMPLES or positives < MIN_POSITIVES:
        need = f"need {MIN_EXAMPLES} and {MIN_POSITIVES}"
        reason = f"{len(rows)} examples and {positives} positives; {need}"
        return out | {"state": "no_labels", "reason": reason}, None
    parts = split_examples(rows)
    report = check_examples(parts, outcome, data_end)
    fit_labels = labels_of(parts["fit"])
    weight = weigh_classes(fit_labels)
    settings = {k: v for k, v in (params or HYPERPARAMETERS).items() if k != "scale_pos_weight"}
    recipe = write_recipe(outcome, settings, weight, draws) | {"split": describe_split(parts)}
    out |= {"recipe": recipe, "trust": report.as_dict()}
    if not report.passed:
        return out | {"state": FAILED, "reason": report.reason}, None
    predict, gains = train(
        to_matrix(parts["fit"]), fit_labels, settings | {"scale_pos_weight": weight}
    )
    calibrator = fit_calibration(
        list(predict(to_matrix(parts["calibration"]))),
        labels_of(parts["calibration"]),
        len(parts["test"]),
    )
    test, labels = parts["test"], labels_of(parts["test"])
    raw = list(predict(to_matrix(test)))
    chances = apply_calibration(calibrator, raw)
    rules = [float(r["rule"] or 0.0) for r in test]
    j = judge_challenger(raw, rules, labels, draws, chances)
    out["trust"] |= {
        "calibrationMethod": calibrator["method"],
        "calibrationBefore": round(measure_calibration(raw, labels), 4),
        "calibrationAfter": round(j.calibration, 4),
        "brierBefore": round(measure_brier(raw, labels), 4),
        "brierAfter": round(measure_brier(chances, labels), 4),
        "reliability": build_reliability(chances, labels),
        "intervals": j.intervals,
        "calibrator": calibrator,
    }
    drivers = rank_drivers(gains, FEATURES, FEATURE_NAMES, to_matrix(rows), labels_of(rows))
    numbers = {"auc": j.auc, "ruleAuc": j.rule_auc, "gapLow": j.gap_low, "liftAtTop": j.lift_at_top}
    numbers = {k: round(v, 4) for k, v in (numbers | {"calibration": j.calibration}).items()}
    found = {"state": j.state, "reason": j.reason, "drivers": drivers}
    return out | numbers | found, Calibrated(predict, calibrator)


def retrain_from_recipe(
    recipe: Recipe, rows: Sequence[dict[str, Any]], train: Trainer, data_end: Any = None
) -> dict[str, Any]:
    outcome = next((k for k, v in LABEL_DEFINITIONS.items() if v == recipe["label"]), "")
    draws = int(recipe["judge"]["draws"])
    model, _ = learn_outcome(rows, train, draws, outcome, data_end, recipe["hyperparameters"])
    return model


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


def recent_scoring(
    scoring: Sequence[dict[str, Any]], chances: Sequence[float]
) -> tuple[list[dict[str, Any]], list[float]]:
    if not scoring:
        return [], []
    now = max(r["ordered"] for r in scoring)
    start = now - timedelta(days=OPEN_DAYS)
    pairs = [(r, p) for r, p in zip(scoring, chances, strict=True) if r["ordered"] >= start]
    return [r for r, _ in pairs], [p for _, p in pairs]


def save_reference(
    ctx: dict[str, Any],
    name: str,
    model: dict[str, Any],
    predict: Predict | None,
    fit: Sequence[dict[str, Any]],
    chances: Sequence[float],
) -> None:
    recent, recent_chances = recent_scoring(ctx["scoring"], chances)
    raw = ctx["raw"]
    train = [r | raw.get(str(r["entity_key"]), {}) for r in fit]
    ref, sample = drift.build_reference(recent, train, recent_chances, KINDS)
    version, store = int(model["version"]), ctx.get("store")
    body: dict[str, Any] = {
        "ref": name,
        "version": version,
        "dataVersion": ctx["data_version"],
        "replay": ctx.get("replay"),
        "builtAt": ctx["stamp"],
        "decider": model.get("decider"),
        "testFrom": model["recipe"].get("split", {}).get("test", {}).get("from"),
        "testEnd": model["recipe"].get("split", {}).get("test", {}).get("to"),
        "bands": model.get("bands", []),
        "failedChecks": model["state"] == FAILED,
        "distribution": ref,
    }
    if store is not None:
        body["sampleKey"] = store.put_rows(
            model_key(name, version, "reference-sample.json.gz"), sample
        )
        saved = getattr(predict, "save", lambda: None)()
        if saved:
            body["modelKey"] = store.put(model_key(name, version, "booster.json"), saved)
    ctx["db"].put_item(TableName=ctx["state_table"], Item=ref_item(name, version, body))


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


def summarize_scores(rows: DataFrame, fixed: float | None = None) -> dict[str, Any]:
    cut = rows.approxQuantile("chance", [1 - TOP_SHARE], 0.001)
    top = fixed if fixed is not None else (cut[0] if cut else 1.0)
    open_rows = rows.where("open")
    watch = open_rows.where(sf.col("chance") > top)
    unreviewed = rows.where("delivered AND NOT reviewed")
    return {
        "scored": rows.count(),
        "topCut": top,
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
    if outcome.get("pack"):
        return {"name": outcome["name"], "state": "no_labels", "examples": 0, "positives": 0} | {
            "reason": outcome["pack"].get("reason", "")
        }
    labelled = None
    if is_goal(outcome["name"]):
        labelled = label_goal_examples(spark, catalog, ctx["base"], outcome)
    examples = build_examples(ctx["base"], ctx["reviews"], outcome["name"], labelled).cache()
    table = f"{catalog}.{NAMESPACE}.{example_table(dataset, outcome['name'])}"
    write_examples(spark, examples, table)
    found = [r.asDict() for r in examples.collect()]
    examples.unpersist()
    name = f"{outcome['name']}@{dataset}"
    current = read_champion(ctx["db"], ctx["state_table"], name)
    champion = load_champion(ctx, name, current) if current is not None else None
    if current is not None and champion is not None:
        return relearn(spark, ctx, outcome, previous, found, (current, champion))
    learned, predict = learn_outcome(
        found, ctx["train"], ctx["draws"], outcome["name"], ctx["data_end"]
    )
    model = {"name": outcome["name"]} | learned
    if model["state"] == "no_labels":
        return model
    model["recipe"] |= {"data": ctx["data"], "code": ctx["code"]}
    fit = add_bands(model, outcome["name"], found)
    model = record_version(
        ctx["db"], ctx["state_table"], name, model, previous, ctx["stamp"], ctx["unit"]
    )
    own_model(ctx["db"], ctx["state_table"], name, ctx["unit"], ctx["stamp"])
    chances = choose_chances(model, predict, ctx["scoring"], outcome["name"])
    save_reference(ctx, name, model, predict, fit, chances)
    return publish_scores(spark, ctx, outcome["name"], model, chances)


def add_bands(model: dict[str, Any], outcome: str, rows: Sequence[dict[str, Any]]) -> list[Any]:
    fit = [r for r in rows if r["split"] == "train"]
    rules = [float(r["rule"] or 0.0) for r in fit]
    model["bands"] = build_bands(outcome, rules, [int(r["label"]) for r in fit])
    model["ruleExamples"] = len(fit)
    return fit


def publish_scores(
    spark: SparkSession,
    ctx: dict[str, Any],
    outcome: str,
    model: dict[str, Any],
    chances: Sequence[float],
    version: int | None = None,
    cut: float | None = None,
) -> dict[str, Any]:
    dataset, catalog = ctx["dataset"], ctx["catalog"]
    scores = f"{catalog}.{NAMESPACE}.{score_table(dataset, outcome)}"
    rows = write_scores(spark, ctx["scoring"], chances, version or model["version"], scores)
    model["scores"] = summarize_scores(rows, cut) | summarize_people(ctx["scoring"], chances)
    model["scores"]["table"] = score_table(dataset, outcome)
    if outcome == "low-score-risk":
        risk = f"risk_{dataset}_product"
        model["scores"]["products"] = write_product_risk(
            rows, ctx["products"], f"{catalog}.{NAMESPACE}.{risk}"
        )
        model["scores"]["productTable"] = risk
    rows.unpersist()
    return model


def read_champion(db: StateTable, table: str, name: str) -> int | None:
    key = {"pk": {"S": f"MODEL#{name}"}, "sk": {"S": "CHAMPION"}}
    got = db.get_item(TableName=table, Key=key).get("Item")
    if not got or int(got.get("ruleVersion", {}).get("N", "0")) != RULE_VERSION:
        return None
    return int(got["version"]["N"])


def load_champion(ctx: dict[str, Any], name: str, version: int) -> Predict | None:
    db, table, store = ctx["db"], ctx["state_table"], ctx.get("store")
    ref = read_ref(db, table, name, version) or {}
    key = {"pk": {"S": f"MODEL#{name}"}, "sk": {"S": f"VERSION#{version:06d}"}}
    item = db.get_item(TableName=table, Key=key).get("Item") or {}
    calibrator = json.loads(item.get("trust", {}).get("S", "{}")).get("calibrator")
    if store is None or not ref.get("modelKey") or not calibrator:
        return None
    return Calibrated(ctx["load"](store.get(ref["modelKey"])), calibrator)


def keep_champion(
    spark: SparkSession,
    ctx: dict[str, Any],
    outcome: str,
    kept: dict[str, Any],
    champion: tuple[int, Predict],
) -> dict[str, Any]:
    version, predict = champion
    kept |= {"decider": "model", "champion": version}
    chances = list(predict(to_matrix(ctx["scoring"]))) if ctx["scoring"] else []
    found = read_override(ctx["db"], ctx["state_table"], f"{outcome}@{ctx['dataset']}", version)
    if found.get("decider") == "rule":
        kept["decider"] = "rule"
        by_band = predict_by_band(kept.get("bands", []))
        chances = by_band([float(r[rule_name(outcome)] or 0.0) for r in ctx["scoring"]])
    elif found.get("calibrator"):
        chances = apply_calibration(found["calibrator"], chances)
    if found:
        kept["override"] = {k: found.get(k) for k in ("version", "rung", "decider", "topCut")}
    cut = found.get("topCut")
    return publish_scores(spark, ctx, outcome, kept, chances, version, cut)


def read_override(db: StateTable, table: str, name: str, version: int) -> dict[str, Any]:
    key = {"pk": {"S": f"REMEDYSTATE#{name}"}, "sk": {"S": "STATE"}}
    item = db.get_item(TableName=table, Key=key).get("Item")
    found: dict[str, Any] = json.loads(item["body"]["S"]) if item else {}
    return found if found.get("forModel") == version else {}


def relearn(
    spark: SparkSession,
    ctx: dict[str, Any],
    outcome: dict[str, Any],
    previous: dict[str, Any],
    found: Sequence[dict[str, Any]],
    pointer: tuple[int, Predict],
) -> dict[str, Any]:
    name = f"{outcome['name']}@{ctx['dataset']}"
    db, table = ctx["db"], ctx["state_table"]
    mode, allowed = retrain.read_mode(outcome)
    current, champion = pointer
    kept = {k: v for k, v in previous.items() if k not in ("proposal", "remedy")}
    kept["name"] = outcome["name"]
    if mode == retrain.OFF or not allowed:
        return skip_relearn(spark, ctx, name, kept, (mode, pointer))
    rows, window = retrain.build_window(found, outcome["name"])
    learned, predict = learn_outcome(
        rows, ctx["train"], ctx["draws"], outcome["name"], ctx["data_end"]
    )
    if learned["state"] == "no_labels" or predict is None:
        kept["remedy"] = {"rung": 3, "mode": mode, "state": "failed", "reason": learned["reason"]}
        retrain.record_event(db, table, name, "failed", learned["reason"], {})
        return keep_champion(spark, ctx, outcome["name"], kept, pointer)
    model = {"name": outcome["name"]} | learned
    model["recipe"] |= {"data": ctx["data"], "code": ctx["code"], "window": window}
    model["recipe"]["replayShare"] = retrain.REPLAY_SHARE
    fit = add_bands(model, outcome["name"], rows)
    test = [r for r in rows if r["split"] == "test"]
    gate = retrain.judge_retrain(
        labels_of(test), predict(to_matrix(test)), champion(to_matrix(test)), ctx["draws"]
    )
    gate |= {"bar": learned["state"] == CHAMPION, "barReason": learned.get("reason", "")}
    gate |= {"current": current, "dataVersion": ctx["data_version"]}
    passed = gate["bar"] and gate["passed"]
    if learned["state"] == CHAMPION and not (passed and mode == retrain.AUTO):
        model["state"] = retrain.PROPOSED if passed else retrain.GATE_FAILED
    model = record_version(db, table, name, model, previous, ctx["stamp"], ctx["unit"])
    gate["version"] = model["version"]
    kept["lastVersion"] = model["version"]
    if model["state"] == CHAMPION:
        retrain.record_event(db, table, name, "applied", applied_text(gate), gate)
        chances = choose_chances(model, predict, ctx["scoring"], outcome["name"])
        save_reference(ctx, name, model, predict, fit, chances)
        return publish_scores(spark, ctx, outcome["name"], model | {"remedy": gate}, chances)
    new_chances = list(predict(to_matrix(ctx["scoring"]))) if ctx["scoring"] else []
    save_reference(ctx, name, model | {"decider": "proposal"}, predict, fit, new_chances)
    if passed:
        retrain.record_proposal(db, table, name, gate | {"state": "waiting"})
    action = "proposed" if passed else "failed"
    retrain.record_event(db, table, name, action, applied_text(gate), gate)
    kept["remedy"] = {"rung": 3, "mode": mode, "state": action} | gate
    return keep_champion(spark, ctx, outcome["name"], kept, pointer)


def skip_relearn(
    spark: SparkSession,
    ctx: dict[str, Any],
    name: str,
    kept: dict[str, Any],
    how: tuple[str, tuple[int, Predict]],
) -> dict[str, Any]:
    mode, pointer = how
    why = skip_reason(mode)
    if mode != retrain.OFF:
        db, table = ctx["db"], ctx["state_table"]
        retrain.record_proposal(db, table, name, {"state": "capped", "reason": why})
        retrain.record_event(db, table, name, "capped", why, {})
    kept["remedy"] = {"rung": retrain.RUNG, "mode": mode, "state": "skipped", "reason": why}
    return keep_champion(spark, ctx, kept["name"], kept, pointer)


def skip_reason(mode: str) -> str:
    if mode == retrain.OFF:
        return "the remedy mode is off, so CEAP trains nothing for this outcome"
    return "a retrain already ran this week, so the next one waits for a person"


def applied_text(gate: dict[str, Any]) -> str:
    verdict = "passed" if gate["bar"] and gate["passed"] else "failed"
    return (
        f"Retrain with replay, version {gate.get('version')}: the gate {verdict}. "
        f"AUC {gate['auc']:.3f} against the champion's {gate['currentAuc']:.3f} "
        f"on the retrain's own test split; the difference is "
        f"{gate['gapLow']:.3f} to {gate['gapHigh']:.3f}."
    )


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
    unit: str = ROOT_UNIT,
) -> dict[str, Any]:
    pk = {"S": f"MODEL#{name}"}
    version = int(previous.get("lastVersion") or previous.get("version") or 0) + 1
    names = ("auc", "ruleAuc", "gapLow", "liftAtTop", "calibration")
    metrics = {k: model[k] for k in names if k in model}
    body = metrics | {"examples": model["examples"], "positives": model["positives"]}
    item = {
        "pk": pk,
        "sk": {"S": f"VERSION#{version:06d}"},
        "version": {"N": str(version)},
        "status": {"S": model["state"]},
        "trainedAt": {"S": stamp},
        "ruleVersion": {"N": str(RULE_VERSION)},
        "metrics": {"S": json.dumps(body, sort_keys=True)},
        "drivers": {"S": json.dumps(model.get("drivers", []))},
        "reason": {"S": model.get("reason", "")},
        "recipe": {"S": json.dumps(model["recipe"], sort_keys=True)},
        "trust": {"S": json.dumps(model["trust"], sort_keys=True)},
    }
    db.put_item(TableName=table, Item=item)
    winner = version if model["state"] == CHAMPION else None
    champion = settle_champion(db, table, pk, winner, unit=unit)
    model["champion"], model["ruleVersion"] = champion, RULE_VERSION
    return model | {"version": version, "trainedAt": stamp}


def own_model(db: StateTable, table: str, name: str, unit: str, stamp: str) -> None:
    key = {"pk": {"S": f"MODEL#{name}"}, "sk": {"S": "OWNER"}}
    if db.get_item(TableName=table, Key=key).get("Item"):
        return
    item = key | {
        "org": {"S": "default"},
        "unit": {"S": unit},
        "at": {"S": stamp},
        "gsi2pk": {"S": f"UNITOBJ#{unit}"},
        "gsi2sk": {"S": f"MODEL#{name}"},
    }
    db.put_item(TableName=table, Item=item, ConditionExpression="attribute_not_exists(pk)")


def settle_champion(
    db: StateTable, table: str, pk: dict[str, str], winner: int | None, unit: str = ROOT_UNIT
) -> int | None:
    pointer_key = {"pk": pk, "sk": {"S": "CHAMPION"}}
    got = db.get_item(TableName=table, Key=pointer_key).get("Item")
    old = int(got["version"]["N"]) if got else None
    if winner is not None:
        pointer = pointer_key | {"version": {"N": str(winner)}}
        db.put_item(TableName=table, Item=pointer | {"ruleVersion": {"N": str(RULE_VERSION)}})
        if winner != old:
            what = f"made version {winner} the champion"
            record_champion(db, table, pk, "promote", what, unit)
        if old is not None and winner != old:
            write_prev(db, table, pk, old, f"version {winner} became the champion")
        return winner
    if old is None:
        return None
    if int(got.get("ruleVersion", {}).get("N", "0")) == RULE_VERSION:
        return old
    db.delete_item(TableName=table, Key=pointer_key)
    version_key = {"pk": pk, "sk": {"S": f"VERSION#{old:06d}"}}
    item = db.get_item(TableName=table, Key=version_key).get("Item")
    if item:
        db.put_item(TableName=table, Item=item | {"status": {"S": RETIRED}})
    what = f"retired version {old}: the rule baseline changed"
    record_champion(db, table, pk, "retire", what, unit)
    write_prev(db, table, pk, old, "the rule baseline changed")
    return None


def record_champion(
    db: StateTable, table: str, pk: dict[str, str], verb: str, what: str, unit: str
) -> None:
    name = pk["S"].removeprefix("MODEL#")
    obj = {"kind": "model", "id": name, "label": name}
    text = f"CEAP (learn run) {what} of {name}"
    audit.record(db, table, datetime.now(UTC), verb, text, obj, unit)


def read_data_version(plan: Plan) -> int:
    replay = plan.get("replay")
    return int(replay["version"]) if replay else int(plan["orders"]["version"])


def build_state(
    plan: Plan, models: list[dict[str, Any]], stamp: str, data_version: int, run_id: str = ""
) -> dict[str, Any]:
    versions = {
        t["dataset"]: int(t["version"])
        for t in (plan.get(p) for p in ("orders", "reviews", "people", "lines", "products"))
        if t
    }
    body: dict[str, Any] = {"status": "ready", "versions": versions, "learnedAt": stamp}
    body["models"] = models
    body["dataVersion"] = data_version
    if run_id:
        body["runId"] = run_id
    if plan.get("replay"):
        body["replay"] = plan["replay"]
    return {
        "pk": {"S": f"BRAIN#{plan['dataset']}"},
        "sk": {"S": "LATEST"},
        "body": {"S": json.dumps(body, sort_keys=True)},
        "at": {"S": stamp},
    }


def list_data(spark: SparkSession, catalog: str, plan: Plan) -> list[dict[str, Any]]:
    tables = (plan.get(p) for p in ("orders", "reviews", "people", "lines", "products"))
    return [
        compact(
            {
                "dataset": t["dataset"],
                "version": int(t["version"]),
                "snapshot": read_snapshot(spark, f"{catalog}.{NAMESPACE}.ds_{t['dataset']}"),
            }
        )
        for t in tables
        if t
    ]


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-brain")
    parser.add_argument("--plan", type=lambda v: check_plan(json.loads(v)), required=True)
    parser.add_argument("--state_table", required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    parser.add_argument("--code_version", default="")
    parser.add_argument("--artifacts_bucket")
    parser.add_argument("--JOB_RUN_ID", default="")
    parser.add_argument("--unit", default=ROOT_UNIT)
    args, _ = parser.parse_known_args(argv)
    return args


def run(
    argv: list[str],
    db: StateTable,
    spark: SparkSession | None = None,
    train: Trainer = train_xgboost,
    draws: int = 1000,
    s3: Any = None,
    load: Callable[[bytes], Any] = load_booster,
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
    ctx |= {
        "train": train,
        "draws": draws,
        "db": db,
        "state_table": args.state_table,
        "unit": args.unit,
    }
    scoring = [r.asDict() for r in build_scoring(base, reviews).collect()]
    ctx |= {"stamp": stamp, "scoring": scoring, "load": load}
    ctx["products"] = read_order_products(spark, args.catalog, plan)
    ctx["data_end"] = base.agg(sf.max("ordered")).collect()[0][0]
    ctx["data"] = list_data(spark, args.catalog, plan)
    ctx["code"] = list_code_versions(args.code_version)
    ctx["raw"] = {str(r["entity_key"]): {k: r[k] for k in ("category", "region")} for r in scoring}
    ctx["data_version"] = read_data_version(plan)
    ctx["replay"] = (plan.get("replay") or {}).get("label")
    if s3 is not None and args.artifacts_bucket:
        ctx["store"] = ModelStore(s3, args.artifacts_bucket)
    for o in plan["outcomes"]:
        if is_goal(o["name"]):
            LABEL_DEFINITIONS[o["name"]] = define_goal(o)
            RULE_NAMES[o["name"]] = GOAL_RULE
    previous = {
        m["name"]: m for m in read_previous(db, args.state_table, plan["dataset"]).get("models", [])
    }
    models = [learn_one(spark, ctx, o, previous.get(o["name"], {})) for o in plan["outcomes"]]
    item = build_state(plan, models, stamp, ctx["data_version"], args.JOB_RUN_ID)
    db.put_item(TableName=args.state_table, Item=item)
    result: dict[str, Any] = json.loads(item["body"]["S"])
    return result
