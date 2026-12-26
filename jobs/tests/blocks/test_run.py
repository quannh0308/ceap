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
    owner = json.dumps([stored["error"], stored["sentence"]])
    assert raw.split()[0] not in owner and "RuntimeError" not in owner
    assert stored["error"]["words"] == f"BlockError: {run.UNEXPECTED}"
    logged = [json.loads(line).get("rawError", "") for line in capsys.readouterr().out.splitlines()]
    assert sum(raw in line for line in logged) == 1


def test_a_block_errors_own_words_stay() -> None:
    assert (
        run.owner_words(run.BlockError("the export has no rows"))
        == "BlockError: the export has no rows"
    )


OWN_ERRORS = ("TrainError", "CandidateError", "BlockError")


def caught_own(handler: object) -> bool:
    import ast

    t = getattr(handler, "type", None)
    names = t.elts if isinstance(t, ast.Tuple) else [t]
    return all(
        getattr(n, "attr", getattr(n, "id", "")) in OWN_ERRORS for n in names if n is not None
    )


def test_no_block_error_carries_an_exception_text() -> None:
    import ast
    import pathlib

    src = pathlib.Path(run.__file__).parents[1]
    bad = []
    for path in src.rglob("*.py"):
        tree = ast.parse(path.read_text())
        own = {
            id(n)
            for h in ast.walk(tree)
            if isinstance(h, ast.ExceptHandler) and caught_own(h)
            for n in ast.walk(h)
        }
        for node in ast.walk(tree):
            if id(node) in own or not isinstance(node, ast.Call):
                continue
            if getattr(node.func, "id", getattr(node.func, "attr", "")) not in (
                "BlockError",
                "CandidateError",
            ):
                continue
            nodes = [n for a in node.args for n in ast.walk(a)]
            via = {id(n.value) for n in nodes if isinstance(n, ast.Attribute)}
            for arg in nodes:
                named = (
                    isinstance(arg, ast.Name)
                    and arg.id in ("e", "err", "exc", "error")
                    and id(arg) not in via
                )
                keyed = isinstance(arg, ast.Constant) and arg.value == "error"
                if named or keyed:
                    bad.append(f"{path}:{node.lineno}")
    assert not bad, f"a block error carries an exception's text: {bad}"
