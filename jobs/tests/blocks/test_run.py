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


RAW = [
    "dial tcp 10.0.12.7:443: connect: connection refused",
    "'NoneType' object has no attribute 'split'",
    "Container killed by YARN for exceeding memory limits",
    'pq: relation "x" does not exist',
    "status 500 Internal Server Error",
    "Code=500 Msg=boom",
]


@pytest.mark.parametrize("raw", RAW)
def test_a_raw_error_reaches_only_the_job_log(raw: str, capsys: pytest.CaptureFixture[str]) -> None:
    s3 = FakeS3()
    args = run.parse_args(argv("train", {}))
    ctx = run.Context(FLOW, "train", {}, "b", s3, None, args)

    def train(c: run.Context) -> run.Result:
        raise RuntimeError(raw)

    with pytest.raises(RuntimeError):
        run.run_block(ctx, {"train": train})
    stored = json.loads(s3.objects["executions/run-1/train/output.json"])
    owner = json.dumps([stored["error"]["words"], stored["sentence"]])
    assert raw.split()[0] not in owner and "RuntimeError" not in owner
    assert stored["error"]["words"] == stored["sentence"] == f"BlockError: {run.UNEXPECTED}"
    assert stored["error"]["cause"] == f"RuntimeError: {raw}"
    out = capsys.readouterr().out.splitlines()
    logged = [json.loads(line).get("rawError", "") for line in out]
    assert sum(raw in line for line in logged) == 1


def test_a_block_errors_own_words_stay() -> None:
    own = run.owner_words(run.BlockError("the export has no rows"))
    assert own == ("BlockError: the export has no rows", "")
    reply = "Unable to locate credentials; dial tcp 172.31.4.9:5439: connect: connection refused"
    words, cause = run.owner_words(run.BlockError("the block app job did not succeed", reply))
    assert reply not in words and cause == reply


# The frozen Glue path (scripts/check-glue-frozen.sh) holds two BlockError sites whose words are
# CEAP's own refusal: the rank job's manifest check and the train learner's refusal reason.
FROZEN = {"blocks/rank.py:52", "blocks/train.py:126"}


def test_no_block_error_words_hold_a_reply() -> None:
    import pathlib

    from tests.blocks.words_scan import scan

    src = pathlib.Path(run.__file__).parents[1]
    bad = [f for f in scan(src) if f.split(": ")[0] not in FROZEN]
    assert not bad, f"a BlockError's words hold text CEAP did not write: {bad}"
