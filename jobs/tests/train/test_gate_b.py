import json
from datetime import date, timedelta
from typing import Any

from pyspark.sql import SparkSession

from ceap_jobs.features.job import build_features
from ceap_jobs.train.job import (
    decide_promotion,
    evaluate_candidate,
    score_rule_order,
    split_by_time,
)
from tests.features.olist import PROGRAM, load_olist
from tests.train.fake_model import train_fake_model

RUN_DAY = date(2018, 10, 1)
BUDGET = 20
MIN_GAIN_AT_BUDGET = 0.02
COLUMNS = ("n_events", "avg_delay_days", "avg_purchase_hour", "avg_purchase_weekday")


def measure_gate_b(spark: SparkSession) -> dict[str, Any]:
    load_olist(spark)
    rows = [r.asDict() for r in build_features(spark, PROGRAM, RUN_DAY).collect()]
    train, by_time = split_by_time(rows)
    validation = sorted(by_time, key=lambda r: str(r["gap_id"]))
    model = train_fake_model(train, COLUMNS)
    labels = [int(r["label"]) for r in validation]
    candidate = [model.predict(r) for r in validation]
    metrics = evaluate_candidate(candidate, score_rule_order(validation), labels, BUDGET)
    return {
        "train": len(train),
        "validation": len(validation),
        "metrics": metrics,
        "decision": decide_promotion(metrics, MIN_GAIN_AT_BUDGET),
        "leaks": sum(
            1
            for r in rows
            if r["last_event_time"] is not None and r["last_event_time"] >= r["action_time"]
        ),
    }


def test_gate_b_response_model_against_the_rule_at_the_same_budget(spark: SparkSession) -> None:
    result = measure_gate_b(spark)
    m = result["metrics"]
    print(json.dumps({**result, "metrics": m.__dict__, "decision": result["decision"].__dict__}))
    assert result["leaks"] == 0
    assert result["validation"] > BUDGET
    assert m.k == BUDGET
    assert (result["decision"].status == "champion") == (m.gain_at_budget >= MIN_GAIN_AT_BUDGET)
    assert (result["train"], result["validation"]) == (1738, 53)
    assert (m.value_at_budget, m.champion_value) == (0.75, 0.85)
    assert round(m.auc, 3) == 0.636
    assert result["decision"].status == "rejected"


def measure_backtest(rows: list[dict[str, Any]], windows: int = 6) -> list[tuple[float, float]]:
    out = []
    labelled = sorted(rows, key=lambda r: r["action_time"])
    for n in range(windows):
        end = labelled[-1]["action_time"] - timedelta(days=28 * n)
        start = end - timedelta(days=28)
        train = [r for r in labelled if r["action_time"] <= start]
        held = sorted(
            (r for r in labelled if start < r["action_time"] <= end), key=lambda r: str(r["gap_id"])
        )
        model = train_fake_model(train, COLUMNS)
        labels = [int(r["label"]) for r in held]
        m = evaluate_candidate(
            [model.predict(r) for r in held], score_rule_order(held), labels, BUDGET
        )
        out.append((m.value_at_budget, m.champion_value))
    return out


def test_gate_b_backtest_over_six_windows(spark: SparkSession) -> None:
    load_olist(spark)
    rows = [r.asDict() for r in build_features(spark, PROGRAM, RUN_DAY).collect()]
    windows = measure_backtest(rows)
    model = sum(w[0] for w in windows) / len(windows)
    rule = sum(w[1] for w in windows) / len(windows)
    print(
        json.dumps(
            {
                "windows": windows,
                "model": model,
                "rule": rule,
                "gain_at_budget": (model - rule) / rule,
            }
        )
    )
    assert windows == [
        (0.75, 0.85),
        (0.9, 0.75),
        (0.8, 0.65),
        (0.85, 0.65),
        (0.95, 0.65),
        (0.9, 0.85),
    ]
    assert model > rule
