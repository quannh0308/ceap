import json

import pytest

from ceap_jobs.blocks import rank, run
from tests.train.test_job import SCORED, FakeBooster, FakeS3, fake_learn

PROGRAM = {
    "Program": "fx-rank",
    "Dataset": "paysim",
    "Rank": {"Label": "is_fraud", "Features": "SELECT 1", "BudgetPerDay": 2},
}


def context(s3: FakeS3) -> run.Context:
    s3.files["executions/r1/data/output.json"] = json.dumps(
        {"data": {"modelPath": "models/fx-rank/2/", "dataVersion": 1}}
    )
    s3.files["executions/r1/target/output.json"] = json.dumps(
        {"data": {"examples": {"table": "p"}}}
    )
    flow = {
        "recipeId": "fx-rank",
        "recipeVersion": 1,
        "runId": "r1",
        "flow": "train",
        "runDay": "2026-12-21",
    }
    argv = [
        "--flow_input",
        json.dumps(flow),
        "--block",
        "train",
        "--carry",
        "{}",
        "--output_key",
        "o",
    ]
    argv += ["--artifacts_bucket", "b"]
    carry = {"data": "executions/r1/data/output.json", "target": "executions/r1/target/output.json"}
    return run.Context(flow, "train", carry, "b", s3, None, run.parse_args(argv))


def test_rank_train_judges_value_at_budget_against_the_action_order() -> None:
    s3 = FakeS3({**SCORED, "p/manifest.json": json.dumps({"recipe": {"path": "program"}})})
    out = rank.run_train(context(s3), PROGRAM, fake_learn(FakeBooster()))
    measured = out.data["measured"]
    assert measured["kind"] == "rank" and measured["rank"]["k"] == 2
    assert measured["rank"]["valueAtBudget"] == 1.0 and "gain at budget" in measured["words"]
    assert out.data["model"] == ["models/fx-rank/2/booster.json", "models/fx-rank/2/trees.json"]
    assert "models/fx-rank/2/trees.json" in s3.files
    assert rank.prefix_of(context(s3), PROGRAM) == "features/fx-rank/2026-12-21"


def test_a_rank_recipe_names_its_query_and_label() -> None:
    with pytest.raises(run.BlockError, match="feature query"):
        rank.rank_of({"Rank": {"Label": "x"}})
