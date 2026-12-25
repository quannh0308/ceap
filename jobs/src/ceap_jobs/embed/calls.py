"""Bedrock calls: InvokeModel for small sets, async segmentation for long video, batch files for
large sets.
"""

import json
import time
from collections.abc import Callable, Iterable, Sequence
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from typing import Any
from urllib.parse import urlparse

from ceap_jobs.embed import models
from ceap_jobs.embed.models import Value, Vec

THREADS = 16
TRIES = 6
ASYNC_POLL_SECONDS = 10
ASYNC_WAIT_SECONDS = 1800
THROTTLED = ("ThrottlingException", "ServiceUnavailableException", "ModelNotReadyException")


@dataclass
class Embedded:
    value: Value
    vector: Vec
    usd: float


def retry(call: Callable[[], Any], sleep: Callable[[float], None] = time.sleep) -> Any:
    for attempt in range(TRIES):
        try:
            return call()
        except Exception as e:
            code = getattr(e, "response", {}).get("Error", {}).get("Code", "")
            if code not in THROTTLED or attempt == TRIES - 1:
                raise
            sleep(min(2**attempt, 30))
    raise RuntimeError("unreachable")


def invoke_one(runtime: Any, v: Value) -> Embedded:
    reply = retry(
        lambda: runtime.invoke_model(
            modelId=v.model,
            body=json.dumps(models.build_body(v)),
            contentType="application/json",
            accept="application/json",
        )
    )
    vector, tokens = models.read_vector(v, json.loads(reply["body"].read()))
    return Embedded(v, vector, models.price(v, tokens))


def invoke_all(runtime: Any, values: Sequence[Value]) -> list[Embedded]:
    with ThreadPoolExecutor(THREADS) as pool:
        return list(pool.map(lambda v: invoke_one(runtime, v), values))


def split_uri(uri: str) -> tuple[str, str]:
    u = urlparse(uri)
    return u.netloc, u.path.lstrip("/")


def embed_long_videos(
    runtime: Any,
    s3: Any,
    values: Sequence[Value],
    out_uri: str,
    sleep: Callable[[float], None] = time.sleep,
) -> list[Embedded]:
    """One segmented async call per object; each span averages the segments that overlap it."""
    by_object: dict[str, list[Value]] = {}
    for v in values:
        by_object.setdefault(v.uri, []).append(v)
    started = {uri: retry(start_async(runtime, uri, out_uri))["invocationArn"] for uri in by_object}
    out: list[Embedded] = []
    for uri, arn in started.items():
        segments = read_async(runtime, s3, arn, sleep)
        for v in by_object[uri]:
            seconds = sum(
                float(s["segmentMetadata"]["segmentEndSeconds"])
                - float(s["segmentMetadata"]["segmentStartSeconds"])
                for s in segments
            )
            out.append(
                Embedded(
                    v,
                    models.average_span(segments, v.start_s, v.end_s),
                    models.USD["video_second"] * seconds / len(by_object[uri]),
                )
            )
    return out


def start_async(runtime: Any, uri: str, out_uri: str) -> Callable[[], Any]:
    return lambda: runtime.start_async_invoke(
        modelId=models.MEDIA_MODEL,
        modelInput=models.build_async_input(uri),
        outputDataConfig={"s3OutputDataConfig": {"s3Uri": out_uri}},
    )


def read_async(
    runtime: Any, s3: Any, arn: str, sleep: Callable[[float], None]
) -> list[dict[str, Any]]:
    waited = 0
    while True:
        job = runtime.get_async_invoke(invocationArn=arn)
        if job["status"] == "Completed":
            break
        if job["status"] == "Failed" or waited > ASYNC_WAIT_SECONDS:
            raise RuntimeError(
                f"async embedding {arn} {job['status']}: {job.get('failureMessage', 'too slow')}"
            )
        sleep(ASYNC_POLL_SECONDS)
        waited += ASYNC_POLL_SECONDS
    bucket, prefix = split_uri(job["outputDataConfig"]["s3OutputDataConfig"]["s3Uri"])
    result = read_json(s3, bucket, f"{prefix.rstrip('/')}/segmented-embedding-result.json")
    segments: list[dict[str, Any]] = []
    for r in result["embeddingResults"]:
        if r.get("status") == "FAILURE":
            raise RuntimeError(f"async embedding {arn}: {r.get('message', r.get('failureReason'))}")
        b, k = split_uri(r["outputFileUri"])
        body = s3.get_object(Bucket=b, Key=k)["Body"].read().decode()
        segments += [json.loads(line) for line in body.splitlines() if line.strip()]
    return segments


def read_json(s3: Any, bucket: str, key: str) -> Any:
    return json.loads(s3.get_object(Bucket=bucket, Key=key)["Body"].read())


def record_id(i: int) -> str:
    return f"r{i:010d}"


def batch_lines(values: Sequence[Value]) -> tuple[bytes, dict[str, str]]:
    """The batch input file and the map from record id to content hash."""
    ids = {record_id(i): v.hash for i, v in enumerate(values)}
    lines = [
        json.dumps({"recordId": record_id(i), "modelInput": models.build_body(v)})
        for i, v in enumerate(values)
    ]
    return ("\n".join(lines) + "\n").encode(), ids


def read_batch_output(
    lines: Iterable[str | bytes], ids: dict[str, str], by_hash: dict[str, Value]
) -> tuple[list[Embedded], list[str]]:
    done: list[Embedded] = []
    failed: list[str] = []
    for line in lines:
        if not line.strip():
            continue
        rec = json.loads(line)
        v = by_hash[ids[rec["recordId"]]]
        if "modelOutput" not in rec:
            failed.append(f"{v.key}: {rec.get('error', {}).get('errorMessage', 'no output')}")
            continue
        vector, tokens = models.read_vector(v, rec["modelOutput"])
        done.append(Embedded(v, vector, models.price(v, tokens, batch=True)))
    return done, failed
