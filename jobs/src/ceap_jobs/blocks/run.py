import argparse
import json
import time
from collections.abc import Callable, Mapping
from dataclasses import dataclass, field
from datetime import UTC, datetime
from typing import Any, Protocol

from ceap_jobs.blocks import contract

FLOWS = {
    "train": ("data", "features", "target", "train", "judge", "accept"),
    "experiment": ("setup", "trial", "compare", "promote"),
}
DPU_USD_HOUR = 0.44
FLEX_USD_HOUR = 0.29
MIN_SECONDS = 60


class Objects(Protocol):
    def put_object(self, **kwargs: Any) -> Any: ...

    def get_object(self, **kwargs: Any) -> Any: ...


class BlockError(Exception):
    """CEAP's own words for a failed block, and apart from them the text under them (a service's
    reply, an error's message): the cause goes to the envelope's cause and the job's log only."""

    def __init__(self, words: str, cause: str = "") -> None:
        super().__init__(words)
        self.words = words
        self.cause = cause


@dataclass
class Result:
    sentence: str
    data: dict[str, Any]
    counts: tuple[int, int, int] = (0, 0, 0)
    cost: float = 0.0


@dataclass
class Context:
    flow: dict[str, Any]
    block: str
    carry: dict[str, str]
    bucket: str
    s3: Objects
    db: Any
    args: argparse.Namespace
    started: float = field(default_factory=time.time)
    spark: Any = None

    def read_json(self, key: str) -> dict[str, Any]:
        body: bytes = self.s3.get_object(Bucket=self.bucket, Key=key)["Body"].read()
        out: dict[str, Any] = json.loads(body)
        return out

    def output_of(self, block: str) -> dict[str, Any]:
        if block not in self.carry:
            raise BlockError(f"the {self.block} block has no output of {block} to read")
        return self.read_json(self.carry[block])

    def main_input(self) -> dict[str, Any]:
        blocks = FLOWS[self.flow["flow"]]
        return self.output_of(blocks[blocks.index(self.block) - 1])

    def put(self, key: str, body: bytes) -> str:
        self.s3.put_object(Bucket=self.bucket, Key=key, Body=body)
        return key

    flex: bool = False

    def glue_cost_of(self, seconds: float, workers: int = 2) -> float:
        rate = FLEX_USD_HOUR if self.flex else DPU_USD_HOUR
        return round(workers * rate * seconds / 3600, 4)

    def glue_cost(self) -> float:
        return self.glue_cost_of(max(time.time() - self.started, MIN_SECONDS))


Handler = Callable[[Context], Result]


def handlers() -> dict[str, Handler]:
    from ceap_jobs.blocks import experiment, train

    return {"target": train.run_target, "train": train.run_train, "trial": experiment.run_trial}


ENTRIES = ("judge", "export", "serve")


def entry_handlers(entry: str) -> dict[str, Handler]:
    if entry not in ENTRIES:
        raise BlockError(f"the recipe job has no entry {entry!r}; known: {', '.join(ENTRIES)}")
    if entry == "export":
        from ceap_jobs.deep.export import run_export

        return {"train": run_export}
    if entry == "serve":
        from ceap_jobs.serve.batch import run_serve

        return {"score": run_serve}
    from ceap_jobs.blocks import judge_step

    return {"train": judge_step.run_judge}


def open_spark(args: argparse.Namespace) -> Any:
    from ceap_jobs.session import Catalog, build_session

    catalog = Catalog(args.catalog, args.catalog_id or None, args.warehouse or None)
    spark = build_session("ceap-recipe", catalog)
    spark.conf.set("spark.sql.execution.arrow.pyspark.enabled", "true")
    return spark


def contract_name(block: str) -> str:
    try:
        return str(contract.load(block)["contract"])
    except FileNotFoundError:
        return f"{block}/1"


def build_envelope(
    ctx: Context, state: str, result: Result | None, error: str | None, cause: str = ""
) -> dict[str, Any]:
    r = result or Result("", {})
    started = datetime.fromtimestamp(ctx.started, UTC)
    return {
        "contract": contract_name(ctx.block),
        "recipeId": ctx.flow["recipeId"],
        "recipeVersion": int(ctx.flow.get("recipeVersion") or 0),
        "modelVersion": int(ctx.flow.get("modelVersion") or 0),
        "block": ctx.block,
        "blockVersion": 1,
        "source": "default",
        "runId": ctx.flow["runId"],
        "startedAt": started.strftime("%Y-%m-%dT%H:%M:%SZ"),
        "endedAt": datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "costUsd": r.cost,
        "state": state,
        "counts": {"in": r.counts[0], "out": r.counts[1], "rejected": r.counts[2]},
        "error": ({"kind": "permanent", "words": error} | ({"cause": cause} if cause else {}))
        if error
        else None,
        "carry": dict(ctx.carry),
        "sentence": r.sentence or (error or ""),
        "data": r.data,
    }


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-recipe")
    for name in ("--flow_input", "--block", "--carry", "--output_key", "--artifacts_bucket"):
        parser.add_argument(name, required=True)
    for name in (
        "--state_table",
        "--catalog_id",
        "--warehouse",
        "--code_version",
        "--block_app_job",
        "--entry",
        "--backend",
        "--candidates",
    ):
        parser.add_argument(name, default="")
    parser.add_argument("--catalog", default="s3tablescatalog")
    args, _ = parser.parse_known_args(argv)
    return args


UNEXPECTED = "the block job stopped on an error CEAP did not expect; the job's logs have it"


def owner_words(e: BaseException) -> tuple[str, str]:
    """CEAP's words for a failed block and, apart, the cause: a BlockError's own words and cause,
    else CEAP's unexpected-error sentence with the error's text as the cause."""
    if isinstance(e, BlockError):
        return f"BlockError: {e.words}"[:2000], e.cause[:4000]
    return f"BlockError: {UNEXPECTED}", f"{type(e).__name__}: {e}"[:4000]


def run_block(ctx: Context, found: Mapping[str, Handler]) -> dict[str, Any]:
    handler = found.get(ctx.block)
    try:
        if handler is None:
            raise BlockError(f"no recipe job code runs the {ctx.block} block")
        result = handler(ctx)
    except Exception as e:
        words, cause = owner_words(e)
        if cause:
            print(
                json.dumps({"rawError": cause, "run": ctx.flow["runId"], "block": ctx.block}),
                flush=True,
            )
        out = build_envelope(ctx, "failed", None, words, cause)
        ctx.put(ctx.args.output_key, json.dumps(out, default=float).encode())
        raise
    out = build_envelope(ctx, "passed", result, None)
    ctx.put(ctx.args.output_key, json.dumps(out, default=float).encode())
    return out


def main(argv: list[str], s3: Objects, db: Any) -> dict[str, Any]:
    args = parse_args(argv)
    flow = json.loads(args.flow_input)
    ctx = Context(flow, args.block, json.loads(args.carry), args.artifacts_bucket, s3, db, args)
    ctx.flex = args.block == "trial"
    found = entry_handlers(args.entry) if args.entry else handlers()
    if args.block in found:
        ctx.spark = open_spark(args)
    return run_block(ctx, found)
