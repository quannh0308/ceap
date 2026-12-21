import io
import json
from typing import Any

import pytest

from ceap_jobs.blocks import run


class FakeS3:
    def __init__(self) -> None:
        self.objects: dict[str, bytes] = {}

    def put_object(self, **kw: Any) -> None:
        self.objects[kw["Key"]] = kw["Body"]

    def get_object(self, **kw: Any) -> dict[str, Any]:
        return {"Body": io.BytesIO(self.objects[kw["Key"]])}


FLOW = {"recipeId": "r1", "recipeVersion": 2, "modelVersion": 1, "runId": "run-1", "flow": "train"}


def argv(block: str, carry: dict[str, str]) -> list[str]:
    return [
        "--flow_input", json.dumps(FLOW), "--block", block, "--carry", json.dumps(carry),
        "--output_key", f"executions/run-1/{block}/output.json", "--artifacts_bucket", "b",
    ]  # fmt: skip


def test_a_block_writes_its_envelope_at_the_output_key() -> None:
    s3 = FakeS3()
    s3.objects["executions/run-1/features/output.json"] = json.dumps({"data": {"n": 3}}).encode()
    args = run.parse_args(argv("target", {"features": "executions/run-1/features/output.json"}))
    ctx = run.Context(FLOW, "target", json.loads(args.carry), "b", s3, None, args)

    def target(c: run.Context) -> run.Result:
        return run.Result(
            "Made 3 examples.",
            {"examples": {"table": "t"}, "n": c.main_input()["data"]["n"]},
            (3, 3, 0),
        )

    out = run.run_block(ctx, {"target": target})
    stored = json.loads(s3.objects["executions/run-1/target/output.json"])
    assert stored == out
    assert out["contract"] == "target/1" and out["state"] == "passed" and out["data"]["n"] == 3
    assert out["counts"] == {"in": 3, "out": 3, "rejected": 0} and out["recipeVersion"] == 2


def test_a_block_with_no_code_fails_and_says_why() -> None:
    s3 = FakeS3()
    with pytest.raises(run.BlockError):
        run.main(argv("compare", {}), s3, None)
    stored = json.loads(s3.objects["executions/run-1/compare/output.json"])
    assert (
        stored["state"] == "failed"
        and "no recipe job code runs the compare block" in stored["error"]["words"]
    )


def test_a_missing_main_input_fails() -> None:
    s3 = FakeS3()
    args = run.parse_args(argv("train", {}))
    ctx = run.Context(FLOW, "train", {}, "b", s3, None, args)
    with pytest.raises(run.BlockError, match="no output of target"):
        run.run_block(ctx, {"train": lambda c: run.Result("", c.main_input())})


def test_glue_cost_counts_at_least_a_minute() -> None:
    ctx = run.Context(FLOW, "train", {}, "b", FakeS3(), None, run.parse_args(argv("train", {})))
    assert ctx.glue_cost() == round(2 * 0.44 * 60 / 3600, 4)
    standard = ctx.glue_cost()
    ctx.flex = True
    assert ctx.glue_cost() < standard
    assert ctx.glue_cost_of(3600, workers=1) == 0.29
