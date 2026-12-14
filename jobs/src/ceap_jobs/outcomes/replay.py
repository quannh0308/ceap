import argparse
import hashlib
import json
import math
import random
from collections.abc import Mapping, Sequence
from dataclasses import asdict, dataclass
from datetime import UTC, date, datetime, timedelta
from typing import Any, Protocol

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.gaps.job import check_program_id
from ceap_jobs.names import check_dataset_id
from ceap_jobs.outcomes.job import (
    ANSWER_DAYS,
    ANSWER_KIND,
    REPLAY_SOURCE,
    ItemQuerier,
    OutcomeError,
    pick_programs,
    read_program,
)
from ceap_jobs.session import Catalog, build_session

MIN_AUC = 0.55
ORGANIC_FACTOR = 0.1
STEPS = 400
LEARNING_RATE = 0.5
PURCHASED = "order_purchase_timestamp"
DELIVERED = "order_delivered_customer_date"
LABEL = "review_score"
RESULT_SCHEMA = (
    "result_id string, run_id string, action_id string, program string, gap_id string, "
    "subject string, field string, kind string, value string, source string, "
    "confidence double, captured_at timestamp"
)


class ConfigStore(ItemQuerier, Protocol):
    def get_item(self, **kwargs: Any) -> Any: ...


class ObjectWriter(Protocol):
    def put_object(self, **kwargs: Any) -> Any: ...


@dataclass(frozen=True)
class ReplayModel:
    weight: float
    bias: float
    mean: float
    scale: float
    auc: float = 0.0


@dataclass(frozen=True)
class Answer:
    gap_id: str
    captured_at: datetime


@dataclass(frozen=True)
class ReplayProgram:
    program: str
    dataset: str
    subject: str
    field: str = LABEL
    catalog: str = "s3tablescatalog"
    organic_factor: float = ORGANIC_FACTOR
    namespace: str = "ceap"
    label_datasets: tuple[str, ...] = ()

    def table(self, name: str) -> str:
        return f"{self.catalog}.{self.namespace}.{name}"


def measure_delay(order: Mapping[str, Any]) -> float | None:
    bought, delivered = order.get(PURCHASED), order.get(DELIVERED)
    if not isinstance(bought, datetime) or not isinstance(delivered, datetime):
        return None
    return (delivered - bought).total_seconds() / 86400


def label_orders(orders: Sequence[Mapping[str, Any]]) -> list[tuple[float, int, datetime]]:
    rows = []
    for order in orders:
        delay = measure_delay(order)
        if delay is not None:
            rows.append((delay, int(order.get(LABEL) not in (None, "")), order[PURCHASED]))
    return sorted(rows, key=lambda row: row[2])


def predict(model: ReplayModel, delay: float) -> float:
    z = model.weight * (delay - model.mean) / model.scale + model.bias
    return 1 / (1 + math.exp(-z))


def fit_weights(rows: Sequence[tuple[float, int, datetime]]) -> ReplayModel:
    xs = [row[0] for row in rows]
    mean = sum(xs) / len(xs)
    scale = math.sqrt(sum((x - mean) ** 2 for x in xs) / len(xs)) or 1.0
    model = ReplayModel(0.0, 0.0, mean, scale)
    for _ in range(STEPS):
        errors = [(predict(model, x) - y, (x - mean) / scale) for x, y, _ in rows]
        weight = model.weight - LEARNING_RATE * sum(e * z for e, z in errors) / len(rows)
        bias = model.bias - LEARNING_RATE * sum(e for e, _ in errors) / len(rows)
        model = ReplayModel(weight, bias, mean, scale)
    return model


def score_auc(model: ReplayModel, orders: Sequence[Mapping[str, Any]]) -> float:
    rows = label_orders(orders)
    ranked = sorted((predict(model, x), y) for x, y, _ in rows)
    positives = sum(y for _, y in ranked)
    negatives = len(ranked) - positives
    if not positives or not negatives:
        return 0.5
    rank_sum = sum(n + 1 for n, (_, y) in enumerate(ranked) if y)
    return (rank_sum - positives * (positives + 1) / 2) / (positives * negatives)


def fit_replay_model(orders: Sequence[Mapping[str, Any]], train_share: float = 0.8) -> ReplayModel:
    rows = label_orders(orders)
    cut = int(len(rows) * train_share)
    if cut == 0 or cut == len(rows):
        raise OutcomeError("replay_model_weak", "too few delivered orders to fit the replay model")
    model = fit_weights(rows[:cut])
    test = [
        {PURCHASED: t, DELIVERED: t + timedelta(days=x), LABEL: y or None} for x, y, t in rows[cut:]
    ]
    return ReplayModel(model.weight, model.bias, model.mean, model.scale, score_auc(model, test))


def seed_of(gap_id: str) -> int:
    return int.from_bytes(hashlib.sha256(f"replay|{gap_id}".encode()).digest()[:8], "big")


def draw_answer(
    model: ReplayModel,
    features: Mapping[str, float],
    gap_id: str,
    arm: str,
    organic_factor: float,
    start: datetime,
) -> Answer | None:
    rng = random.Random(seed_of(gap_id))
    p = predict(model, features["delay_days"])
    if arm == "holdout":
        p *= organic_factor
    if rng.random() >= p:
        return None
    return Answer(gap_id, start + timedelta(seconds=rng.randrange(ANSWER_DAYS * 86400)))


def read_labels(spark: SparkSession, p: ReplayProgram) -> DataFrame:
    for dataset in p.label_datasets:
        table = spark.table(p.table(f"ds_{check_dataset_id(dataset)}"))
        if {p.subject, LABEL} <= set(table.columns):
            return table.groupBy(p.subject).agg(sf.max(LABEL).alias(LABEL))
    raise OutcomeError("replay_label_missing", f"no {LABEL} in {p.dataset} or the tables it joins")


def read_orders(spark: SparkSession, p: ReplayProgram) -> list[dict[str, Any]]:
    orders = spark.table(p.table(f"ds_{check_dataset_id(p.dataset)}"))
    if LABEL not in orders.columns:
        orders = orders.join(read_labels(spark, p), p.subject, "left")
    rows = orders.select(p.subject, PURCHASED, DELIVERED, LABEL).collect()
    return [row.asDict() for row in rows]


def read_replayable(spark: SparkSession, p: ReplayProgram) -> list[dict[str, Any]]:
    mine = sf.col("program") == p.program
    asked = (sf.col("arm") == "treated") & (sf.col("kind") == ANSWER_KIND)
    asked = asked & (sf.col("status") == "executed")
    actions = spark.table(p.table("actions")).where(mine & ~sf.col("dry_run"))
    picked = actions.where(asked | (sf.col("arm") == "holdout"))
    gaps = spark.table(p.table("gaps")).where(mine).select("run_id", "gap_id", "run_day", "field")
    rows = picked.select("run_id", "gap_id", "subject", "arm", "action_id", "executed_at")
    return [r.asDict() for r in rows.join(gaps, ["run_id", "gap_id"]).collect()]


def build_answer_row(p: ReplayProgram, gap: Mapping[str, Any], answer: Answer) -> tuple[Any, ...]:
    return (
        f"replay-{answer.gap_id}-{gap['run_id']}",
        gap["run_id"],
        gap["action_id"] if gap["arm"] == "treated" else None,
        p.program,
        answer.gap_id,
        gap["subject"],
        gap["field"],
        ANSWER_KIND,
        "replayed",
        REPLAY_SOURCE,
        None,
        answer.captured_at,
    )


def draw_answers(
    p: ReplayProgram,
    model: ReplayModel,
    gaps: Sequence[Mapping[str, Any]],
    orders: Mapping[str, float],
    as_of: date,
) -> list[tuple[Any, ...]]:
    out = []
    for gap in gaps:
        delay = orders.get(str(gap["subject"]))
        start = gap["executed_at"] or datetime.combine(gap["run_day"], datetime.min.time())
        answer = (
            None
            if delay is None
            else draw_answer(
                model, {"delay_days": delay}, gap["gap_id"], gap["arm"], p.organic_factor, start
            )
        )
        if answer is not None and answer.captured_at.date() <= as_of:
            out.append(build_answer_row(p, gap, answer))
    return out


def replay_results(
    spark: SparkSession, program: ReplayProgram, model: ReplayModel, as_of: date
) -> DataFrame:
    orders = read_orders(spark, program)
    delays = {str(o[program.subject]): d for o in orders if (d := measure_delay(o)) is not None}
    rows = draw_answers(program, model, read_replayable(spark, program), delays, as_of)
    return spark.createDataFrame(rows, RESULT_SCHEMA)


def write_results(spark: SparkSession, results: DataFrame, table: str) -> int:
    results.createOrReplaceTempView("replayed_results")
    spark.sql(
        f"MERGE INTO {table} t USING replayed_results s ON t.result_id = s.result_id "
        "WHEN NOT MATCHED THEN INSERT *"
    )
    return results.count()


def store_model(s3: ObjectWriter, bucket: str, program: str, model: ReplayModel) -> None:
    body = json.dumps(asdict(model)).encode()
    s3.put_object(Bucket=bucket, Key=f"replay/{program}/model.json", Body=body)


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-replay")
    parser.add_argument("--program", type=check_program_id)
    parser.add_argument("--as_of", type=date.fromisoformat, default=datetime.now(UTC).date())
    parser.add_argument("--state_table", required=True)
    parser.add_argument("--artifacts_bucket", required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    args, _ = parser.parse_known_args(argv)
    return args


def fit_checked_model(spark: SparkSession, program: ReplayProgram) -> ReplayModel:
    model = fit_replay_model(read_orders(spark, program))
    print(json.dumps({"event": "replay_model_fitted", "auc": round(model.auc, 4)}))
    if model.auc < MIN_AUC:
        raise OutcomeError(
            "replay_model_weak", f"replay model AUC {model.auc:.3f} is below {MIN_AUC}"
        )
    return model


def read_replay(db: ConfigStore, table: str, program: str) -> float | None:
    key = {"pk": {"S": f"PROGRAM#{program}"}, "sk": {"S": "EXECUTOR#ask"}}
    item = db.get_item(TableName=table, Key=key, ConsistentRead=True).get("Item") or {}
    replay = item.get("replay", {}).get("M", {})
    if not replay.get("enabled", {}).get("BOOL"):
        return None
    return float(replay.get("organicFactor", {}).get("N") or ORGANIC_FACTOR)


def replay_program(
    spark: SparkSession, db: ConfigStore, s3: ObjectWriter, args: argparse.Namespace, pid: str
) -> int:
    factor = read_replay(db, args.state_table, pid)
    if factor is None:
        return 0
    stored = read_program(db, args.state_table, pid, args.catalog)
    program = ReplayProgram(
        stored.program,
        stored.dataset,
        stored.subject,
        catalog=args.catalog,
        organic_factor=factor,
        label_datasets=stored.joins,
    )
    model = fit_checked_model(spark, program)
    store_model(s3, args.artifacts_bucket, program.program, model)
    results = replay_results(spark, program, model, args.as_of)
    return write_results(spark, results, program.table("results"))


def run(argv: list[str], db: ConfigStore, s3: ObjectWriter) -> int:
    args = parse_args(argv)
    spark = build_session("ceap-replay", Catalog(args.catalog, args.catalog_id, args.warehouse))
    return sum(replay_program(spark, db, s3, args, pid) for pid in pick_programs(spark, args))
