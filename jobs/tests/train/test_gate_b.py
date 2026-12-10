import json
from datetime import date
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
from tests.train.fake_sagemaker import train_fake_model

RUN_DAY = date(2018, 10, 1)
BUDGET = 20
MIN_LIFT = 0.02
COLUMNS = ("n_events", "avg_delay_days", "avg_purchase_hour", "avg_purchase_weekday")


def measure_gate_b(spark: SparkSession) -> dict[str, Any]:
    load_olist(spark)
    rows = [r.asDict() for r in build_features(spark, PROGRAM, RUN_DAY).collect()]
    train, validation = split_by_time(rows)
    model = train_fake_model(train, COLUMNS)
    labels = [int(r["label"]) for r in validation]
    candidate = [model.predict(r) for r in validation]
    metrics = evaluate_candidate(candidate, score_rule_order(validation), labels, BUDGET)
    return {
        "train": len(train),
        "validation": len(validation),
        "metrics": metrics,
        "decision": decide_promotion(metrics, MIN_LIFT),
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
    assert (result["decision"].status == "champion") == (m.lift >= MIN_LIFT)
    assert (result["train"], result["validation"]) == (1738, 53)
    assert (m.value_at_budget, m.champion_value) == (0.75, 0.65)
    assert round(m.auc, 3) == 0.636
