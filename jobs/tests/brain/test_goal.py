import json
from datetime import timedelta
from typing import Any

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.brain.bands import label_band
from ceap_jobs.brain.examples import build_base, check_plan, label_goal_examples
from ceap_jobs.brain.goal import to_spark
from ceap_jobs.brain.job import run
from tests.brain.test_brain import START, plan, shop, train_sklearn
from tests.checks.test_job import FakeDb

__all__ = ["shop"]


def goal_outcome(condition: str = '"score" = 5', horizon: int = 60) -> dict[str, Any]:
    spec = {"table": "b_reviews", "version": 2, "key": "order_id", "time": "created"}
    return {
        "name": "goal-any-good-review",
        "custom": spec | {"condition": condition, "horizonDays": horizon},
    }


def test_goal_conditions_pass_the_same_rules_as_the_validator() -> None:
    assert to_spark('"score" IN (4, 5)') == "`score` IN ( 4 , 5 )"
    assert to_spark('"score" >= 4 AND length(trim("message")) > 0') == (
        "`score` >= 4 AND length ( trim ( `message` ) ) > 0"
    )
    for bad in ("", "x; delete", "reflect('java.lang.Runtime', 'exec') = 1", "(a = 1", "a" * 501):
        with pytest.raises(ValueError):
            to_spark(bad)
    p = plan("b")
    p["outcomes"] = [goal_outcome()]
    assert check_plan(p)["outcomes"][0]["name"] == "goal-any-good-review"
    spec = goal_outcome()["custom"]
    for broken in (
        {"name": "goal-x"},
        goal_outcome(horizon=0),
        goal_outcome() | {"custom": spec | {"key": ""}},
        goal_outcome() | {"custom": spec | {"time": "a;b"}},
        goal_outcome('"bad name;" = 1'),
    ):
        p["outcomes"] = [broken]
        with pytest.raises(ValueError):
            check_plan(p)


def test_a_goal_outcome_is_labelled_learned_and_scored(
    spark: SparkSession, shop: dict[str, Any]
) -> None:
    base, _ = build_base(spark, "local", shop)
    rows = label_goal_examples(spark, "local", base, goal_outcome()).collect()
    last = START + timedelta(days=400)
    assert rows and all(r["label_time"] <= last for r in rows)
    assert 0 < sum(r["label"] for r in rows) < len(rows)
    assert all(r["rule"] == r["past_orders"] for r in rows)
    p = dict(shop) | {"outcomes": [goal_outcome()]}
    argv = ["--plan", json.dumps(p), "--state_table", "t", "--catalog", "local"]
    model = run(argv, FakeDb(), spark, train_sklearn, draws=50)["models"][0]
    assert model["name"] == "goal-any-good-review"
    assert model["examples"] == len(rows)
    assert model["recipe"]["label"]["horizonDays"] == 60
    assert model["recipe"]["rule"]["name"] == "the buyer's earlier orders, most first"
    assert model["scores"]["scored"] == 1500
    assert label_band("goal-any-good-review", 0, 2) == "0 to 2 earlier orders"
