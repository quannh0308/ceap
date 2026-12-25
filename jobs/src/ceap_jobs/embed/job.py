"""The embed job. prepare masks, hashes and looks values up in the cache, embeds small sets and
long video itself and writes batch files for large sets; the state machine runs the batch jobs;
collect reads them, fills the cache and writes the e_ vectors, the column facts and the
embedding_share drift items.
"""

import argparse
import io
import itertools
import json
import os
import re
import time
from collections.abc import Callable, Sequence
from dataclasses import dataclass, field
from typing import Any
from urllib.parse import urlparse

import numpy as np

from ceap_jobs.embed import calls, ledger, models, understand
from ceap_jobs.embed.models import Value, Vec
from ceap_jobs.personal.detect import PATTERNS_ENV, mask_text

INVOKE_MAX = 5000
OUTPUT_CHUNK = 5000
PATTERNS_LOCAL = "/tmp/ceap-personal-patterns.json"
BATCH_MIN = 100
BATCH_FLOOR_USD = 0.01
NAME_USD_PER_1K = (0.001, 0.005)
EMBED_PREFIX = "embed/"
NAME_PROFILE = "us.anthropic.claude-haiku-4-5-20251001-v1:0"
NAME_PROMPT = (
    "These texts fall in one group. Name the group in at most 5 plain words. "
    "Reply with the name only.\n\n"
)
OBJECT_COLUMNS = {"start": "start_s", "end": "end_s", "duration": "duration_seconds", "tag": "etag"}


@dataclass
class Clients:
    s3: Any
    runtime: Any
    db: Any


@dataclass
class Run:
    family: str
    run_id: str
    bucket: str
    input: str
    columns: dict[str, str]
    key_column: str
    state_table: str
    ref_groups: str = ""
    invoke_max: int = INVOKE_MAX
    counts: dict[str, int] = field(default_factory=dict)

    @property
    def prefix(self) -> str:
        return f"{EMBED_PREFIX}{self.family}/{self.run_id}/"

    def uri(self, key: str) -> str:
        return f"s3://{self.bucket}/{self.prefix}{key}"


def parse_columns(text: str) -> dict[str, str]:
    out = {}
    for part in filter(None, (p.strip() for p in text.split(","))):
        name, _, kind = part.partition(":")
        if kind not in models.KINDS:
            raise ValueError(
                f"column {name} has kind {kind!r}; the embed job takes {', '.join(models.KINDS)}"
            )
        out[name] = kind
    if not out:
        raise ValueError("the embed job needs --columns name:kind")
    return out


def read_rows(s3: Any, spark: Any, source: str) -> list[dict[str, Any]]:
    """Rows of a JSON Lines object, a Parquet prefix or a lake table."""
    if source.endswith(".jsonl"):
        u = urlparse(source)
        body = s3.get_object(Bucket=u.netloc, Key=u.path.lstrip("/"))["Body"].read().decode()
        return [json.loads(line) for line in body.splitlines() if line.strip()]
    frame = spark.read.parquet(source) if source.startswith("s3://") else spark.table(source)
    return [r.asDict() for r in frame.toLocalIterator()]


def to_values(rows: Sequence[dict[str, Any]], run: Run) -> list[Value]:
    out: list[Value] = []
    for i, row in enumerate(rows):
        key = str(row.get(run.key_column, i))
        for column, kind in run.columns.items():
            raw = row.get(column)
            if raw is None:
                continue
            if kind == models.TEXT:
                text, found = mask_text(str(raw))
                v = Value(key, column, kind, text=text, masked=bool(found))
            else:
                v = Value(
                    key,
                    column,
                    kind,
                    uri=str(raw),
                    tag=str(row.get(OBJECT_COLUMNS["tag"]) or ""),
                    start_s=_num(row.get(OBJECT_COLUMNS["start"])),
                    end_s=_num(row.get(OBJECT_COLUMNS["end"])),
                    duration_s=_num(row.get(OBJECT_COLUMNS["duration"])),
                )
            v.hash = models.content_hash(v)
            out.append(v)
    return out


def _num(x: Any) -> float | None:
    return None if x is None or x == "" else float(x)


def unique(values: Sequence[Value]) -> list[Value]:
    seen: dict[str, Value] = {}
    for v in values:
        seen.setdefault(v.hash, v)
    return list(seen.values())


def plan_paths(
    new: Sequence[Value], invoke_max: int
) -> tuple[list[Value], list[Value], dict[str, list[Value]]]:
    """Long video to async; per model, more than invoke_max values (and at least Bedrock's 100) to
    batch.
    """
    long_video = [v for v in new if v.needs_async]
    by_model: dict[str, list[Value]] = {}
    for v in new:
        if not v.needs_async:
            by_model.setdefault(v.model, []).append(v)
    invoke: list[Value] = []
    batch: dict[str, list[Value]] = {}
    for model, vs in by_model.items():
        if len(vs) > invoke_max and len(vs) >= BATCH_MIN:
            batch[model] = vs
        else:
            invoke += vs
    return long_video, invoke, batch


def slug(text: str) -> str:
    """Letters, digits and dashes only, as Bedrock job names and S3 folders take them."""
    return re.sub(r"[^A-Za-z0-9-]+", "-", text).strip("-")


def prepare(run: Run, c: Clients, cache: Any) -> dict[str, Any]:
    values = to_values(read_rows(c.s3, getattr(cache, "spark", None), run.input), run)
    distinct = unique(values)
    cached = cache.read(v.hash for v in distinct)
    new = [v for v in distinct if v.hash not in cached]
    long_video, invoke, batch = plan_paths(new, run.invoke_max)
    done = calls.invoke_all(c.runtime, invoke)
    done += calls.embed_long_videos(c.runtime, c.s3, long_video, run.uri("async/"))
    cache.append(done)
    tokens = sum(
        len(e.value.text) // models.CHARS_PER_TOKEN for e in done if e.value.kind == models.TEXT
    )
    ledger.add_embed_spend(
        c.db, run.state_table, run.family, tokens, sum(e.usd for e in done), len(done)
    )
    jobs = []
    for model, vs in batch.items():
        body, ids = calls.batch_lines(vs)
        base = f"batch/{slug(model)}/"
        c.s3.put_object(Bucket=run.bucket, Key=run.prefix + base + "input.jsonl", Body=body)
        c.s3.put_object(
            Bucket=run.bucket, Key=run.prefix + base + "ids.json", Body=json.dumps(ids).encode()
        )
        jobs.append(
            {
                "model": model,
                "records": len(vs),
                "input": run.uri(base + "input.jsonl"),
                "output": run.uri(base + "out/"),
                "jobName": slug(f"ceap-{run.family}-{run.run_id}-{model}")[:63],
                "estimateUsd": round(
                    max(BATCH_FLOOR_USD, 2 * sum(models.price(v, 0, batch=True) for v in vs)), 4
                ),
            }
        )
    plan = {
        "family": run.family,
        "runId": run.run_id,
        "counts": {
            "values": len(values),
            "distinct": len(distinct),
            "cached": len(cached),
            "new": len(new),
            "invoked": len(invoke),
            "async": len(long_video),
            "batched": sum(len(v) for v in batch.values()),
            "masked": sum(1 for v in values if v.masked),
        },
        "batch": jobs,
        "spendUsd": round(sum(e.usd for e in done), 6),
    }
    c.s3.put_object(Bucket=run.bucket, Key=run.prefix + "plan.json", Body=json.dumps(plan).encode())
    return plan


def collect_batch(
    run: Run, c: Clients, cache: Any, plan: dict[str, Any], values: Sequence[Value]
) -> dict[str, Any]:
    by_hash = {v.hash: v for v in values}
    added, failed, usd, tokens = 0, [], 0.0, 0
    for job in plan["batch"]:
        base = run.prefix + f"batch/{slug(job['model'])}/"
        ids = json.loads(c.s3.get_object(Bucket=run.bucket, Key=base + "ids.json")["Body"].read())
        listed = c.s3.list_objects_v2(Bucket=run.bucket, Prefix=base + "out/").get("Contents", [])
        outs = [o["Key"] for o in listed if o["Key"].endswith(".jsonl.out")]
        if not outs:
            raise RuntimeError(f"the batch job for {job['model']} wrote no output under {base}out/")
        for key in outs:
            lines = c.s3.get_object(Bucket=run.bucket, Key=key)["Body"].iter_lines()
            while chunk := list(itertools.islice(lines, OUTPUT_CHUNK)):
                done, bad = calls.read_batch_output(chunk, ids, by_hash)
                added += cache.append(done)
                usd += sum(e.usd for e in done)
                tokens += sum(len(e.value.text) // models.CHARS_PER_TOKEN for e in done)
                failed += bad
    ledger.add_embed_spend(c.db, run.state_table, run.family, tokens, usd, added)
    return {
        "batchEmbedded": added,
        "batchFailed": len(failed),
        "failedExamples": failed[:20],
        "batchUsd": round(usd, 6),
    }


def write_vectors(run: Run, c: Clients, column: str, keys: Sequence[str], x: Vec) -> str:
    import pyarrow as pa
    import pyarrow.parquet as pq

    table = pa.table({"key": list(keys)} | {f"e_{i}": x[:, i] for i in range(x.shape[1])})
    buf = io.BytesIO()
    pq.write_table(table, buf, compression="zstd")
    key = run.prefix + f"vectors/{column}.parquet"
    c.s3.put_object(Bucket=run.bucket, Key=key, Body=buf.getvalue())
    return f"s3://{run.bucket}/{key}"


@dataclass
class Namer:
    """Asks Bedrock to name a group from at most 5 examples, and keeps its tokens for the ledger."""

    runtime: Any
    tokens_in: int = 0
    tokens_out: int = 0
    tries: int = 0

    def __call__(self, examples: list[str]) -> str | None:
        text = NAME_PROMPT + "\n".join(f"- {e[:300]}" for e in examples)
        reply = calls.retry(
            lambda: self.runtime.converse(
                modelId=NAME_PROFILE,
                messages=[{"role": "user", "content": [{"text": text}]}],
                inferenceConfig={"maxTokens": 20, "temperature": 0},
            )
        )
        usage = reply.get("usage", {})
        self.tokens_in += int(usage.get("inputTokens", 0))
        self.tokens_out += int(usage.get("outputTokens", 0))
        self.tries += 1
        return (
            str(reply["output"]["message"]["content"][0]["text"]).strip().strip('."')[:60] or None
        )

    @property
    def usd(self) -> float:
        return (self.tokens_in * NAME_USD_PER_1K[0] + self.tokens_out * NAME_USD_PER_1K[1]) / 1000


def collect(
    run: Run,
    c: Clients,
    cache: Any,
    detect: understand.Detect | None,
    name: Callable[[list[str]], str | None] | None,
) -> dict[str, Any]:
    plan = json.loads(
        c.s3.get_object(Bucket=run.bucket, Key=run.prefix + "plan.json")["Body"].read()
    )
    values = to_values(read_rows(c.s3, getattr(cache, "spark", None), run.input), run)
    out: dict[str, Any] = {"counts": plan["counts"]} | collect_batch(
        run, c, cache, plan, unique(values)
    )
    vectors = cache.read(v.hash for v in values)
    ref = read_ref(c, run.ref_groups)
    facts, drift, files, missing = [], [], {}, 0
    for column, kind in run.columns.items():
        vs = [v for v in values if v.column == column and v.hash in vectors]
        missing += sum(1 for v in values if v.column == column and v.hash not in vectors)
        if not vs:
            continue
        x = np.vstack([vectors[v.hash] for v in vs])
        files[column] = write_vectors(run, c, column, [v.key for v in vs], x)
        shown = [v.text if v.kind == models.TEXT else v.uri for v in vs]
        f = understand.understand_column(
            column,
            kind,
            x,
            shown,
            detect if kind == models.TEXT else None,
            name if kind == models.TEXT else None,
        )
        f["maskedShare"] = round(sum(1 for v in vs if v.masked) / len(vs), 4)
        facts.append(f)
        if column in ref:
            drift.append(understand.embedding_share(column, ref[column], x))
    out |= {"vectors": files, "notEmbedded": missing, "facts": facts, "drift": drift}
    if isinstance(name, Namer) and name.tries:
        model = NAME_PROFILE.split(".", 1)[1].split("-2025")[0]
        ledger.add_model_spend(
            c.db,
            run.state_table,
            run.family,
            model,
            name.tokens_in,
            name.tokens_out,
            name.usd,
            name.tries,
        )
        out["namingUsd"] = round(name.usd, 6)
    for name_, body in (
        ("facts.json", {"columns": facts}),
        ("drift.json", {"features": drift}),
        ("result.json", out),
    ):
        c.s3.put_object(
            Bucket=run.bucket, Key=run.prefix + name_, Body=json.dumps(body, default=float).encode()
        )
    return out


def read_ref(c: Clients, uri: str) -> dict[str, Any]:
    if not uri:
        return {}
    u = urlparse(uri)
    body = json.loads(c.s3.get_object(Bucket=u.netloc, Key=u.path.lstrip("/"))["Body"].read())
    return {f["column"]: f for f in body["columns"] if f.get("groups")}


def fetch_patterns(s3: Any, uri: str, into: str = PATTERNS_LOCAL) -> None:
    """The shared personal patterns file, copied from S3: the same file Go embeds."""
    u = urlparse(uri)
    with open(into, "wb") as f:
        f.write(s3.get_object(Bucket=u.netloc, Key=u.path.lstrip("/"))["Body"].read())
    os.environ[PATTERNS_ENV] = into


def parse_args(argv: Sequence[str]) -> argparse.Namespace:
    p = argparse.ArgumentParser(prog="ceap-embed")
    for n in (
        "--step",
        "--family",
        "--run_id",
        "--input",
        "--columns",
        "--artifacts_bucket",
        "--state_table",
    ):
        p.add_argument(n, required=True)
    for n in (
        "--key_column",
        "--ref_groups",
        "--invoke_max",
        "--catalog",
        "--catalog_id",
        "--warehouse",
        "--personal_patterns",
    ):
        p.add_argument(n, default="", nargs="?", const="")
    args, _ = p.parse_known_args(argv)
    return args


def build_run(a: argparse.Namespace) -> Run:
    return Run(
        family=a.family,
        run_id=a.run_id,
        bucket=a.artifacts_bucket,
        input=a.input,
        columns=parse_columns(a.columns),
        key_column=a.key_column or "key",
        state_table=a.state_table,
        ref_groups=a.ref_groups,
        invoke_max=int(a.invoke_max or INVOKE_MAX),
    )


def main(argv: Sequence[str]) -> dict[str, Any]:
    import boto3

    from ceap_jobs.embed.cache import Cache, cache_table
    from ceap_jobs.session import Catalog, build_session

    a = parse_args(argv)
    run = build_run(a)
    if a.personal_patterns:
        fetch_patterns(boto3.client("s3"), a.personal_patterns)
    spark = build_session(
        "ceap-embed",
        Catalog(a.catalog or "s3tablescatalog", a.catalog_id or None, a.warehouse or None),
    )
    cache = Cache(spark, cache_table(a.catalog or "s3tablescatalog", run.family))
    c = Clients(boto3.client("s3"), boto3.client("bedrock-runtime"), boto3.client("dynamodb"))
    started = time.time()
    if a.step == "prepare":
        result = prepare(run, c, cache)
    elif a.step == "collect":
        result = collect(run, c, cache, understand.lingua_detector(), Namer(c.runtime))
    else:
        raise ValueError(f"the embed job has no step {a.step!r}; known: prepare, collect")
    print(
        json.dumps(
            {
                "step": a.step,
                "seconds": round(time.time() - started, 1),
                "counts": result.get("counts"),
            }
        )
    )
    return result
