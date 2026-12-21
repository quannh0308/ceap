import json
import random
from typing import Any

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.blocks import event, run, train
from tests.brain.test_brain import make_shop, plan, write_table
from tests.train.test_job import FakeS3


@pytest.fixture(scope="module")
def repurchase(spark: SparkSession) -> dict[str, Any]:
    data = make_shop(3000)
    rng = random.Random(5)
    data["people"] = [(b, f"u{rng.randrange(1000)}", s) for b, _, s in data["people"]]
    data["orders"] = [
        (o, None if i % 10 == 0 else b, *rest) for i, (o, b, *rest) in enumerate(data["orders"])
    ]
    cols = ["order_id", "customer_id", "bought", "delivered", "estimated", "future_low"]
    write_table(spark, "ev_orders", data["orders"], cols)
    write_table(spark, "ev_reviews", data["reviews"], ["order_id", "score", "message", "created"])
    write_table(spark, "ev_people", data["people"], ["customer_id", "unique_id", "state"])
    write_table(spark, "ev_items", data["lines"], ["order_id", "product_id", "price", "freight"])
    products = ["product_id", "category", "photos", "description"]
    write_table(spark, "ev_products", data["products"], products)
    compiled = dict(plan("ev"))
    compiled["outcomes"] = [
        {"name": "repurchase", "label": "The buyer orders again within 90 days", "horizonDays": 90}
    ]
    return {"purpose": "classify", "plan": compiled, "brain": None}


def context(s3: FakeS3, spark: SparkSession, block: str, origin: str = "") -> run.Context:
    flow = {"recipeId": "ev-repeat", "recipeVersion": 1, "runId": "r1", "flow": "train"}
    flow["origin"] = origin
    argv = ["--flow_input", json.dumps(flow), "--block", block, "--carry", "{}"]
    argv += ["--output_key", "o", "--artifacts_bucket", "b", "--catalog", "local"]
    carry = {b: f"executions/r1/{b}/output.json" for b in ("data", "features", "target")}
    ctx = run.Context(flow, block, carry, "b", s3, None, run.parse_args(argv))
    ctx.spark = spark
    return ctx


def test_a_repurchase_recipe_trains_as_blocks_and_judges_pr_auc_on_a_later_window(
    spark: SparkSession, repurchase: dict[str, Any]
) -> None:
    s3 = FakeS3({})
    data = {"data": {"compiled": repurchase, "modelPath": "models/ev-repeat/1/"}}
    s3.files["executions/r1/data/output.json"] = json.dumps(data)
    s3.files["executions/r1/features/output.json"] = json.dumps({"data": {}})
    target = train.run_target(context(s3, spark, "target"))
    assert target.data["horizonDays"] == 90 and target.data["positives"] > 0
    assert "90-day horizon" in target.sentence
    examples = spark.table(target.data["examples"]["table"])
    assert examples.where("entity_key = 'o0'").count() == 0
    s3.files["executions/r1/target/output.json"] = json.dumps({"data": target.data})
    out = train.run_train(context(s3, spark, "train"))
    judged = out.data["measured"]["judge"]
    assert {"pr_auc", "rule_pr_auc", "pr_auc_low", "passed"} <= set(judged)
    assert out.data["measured"]["rule"] == "days since the buyer's last order, most recent first"
    assert out.data["testWindow"]["rows"] > 0
    assert all(f.startswith("r_") for f in out.data["features"])
    assert "models/ev-repeat/1/trees.json" in s3.files


def test_an_origin_cuts_the_orders_so_labels_end_by_the_as_of_day(
    repurchase: dict[str, Any],
) -> None:
    cut = event.plan_of(repurchase, "2017-06-01")
    assert cut["replay"] == {"version": 2, "cut": "2017-06-01"}
    assert "replay" not in event.plan_of(repurchase, "")


def test_a_custom_label_trains_as_a_goal_with_its_own_rule(repurchase: dict[str, Any]) -> None:
    custom = dict(repurchase["plan"])
    goal = {"table": "ev_reviews", "version": 2, "key": "order_id", "time": "created"}
    goal |= {"condition": "score <= 2", "horizonDays": 30}
    custom["outcomes"] = [{"name": "ev-low", "custom": goal}]
    p = event.plan_of({"plan": custom}, "")
    assert p["outcomes"][0]["name"] == "goal-ev-low"
    assert (
        event.spec_of(p["outcomes"][0])["rule"]["words"] == "the buyer's earlier orders, most first"
    )
