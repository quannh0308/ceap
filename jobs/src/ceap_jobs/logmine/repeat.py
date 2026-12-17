import argparse
import gzip
import hashlib
import json
import os
import time
import urllib.request
import zipfile
from collections.abc import Callable, Iterable, Iterator
from datetime import date, timedelta
from pathlib import Path
from typing import Any

import boto3
from pyspark.sql import SparkSession

from ceap_jobs.data.telco import write_telco

SOURCE_URL = "https://zenodo.org/records/8196385/files/HDFS_v1.zip?download=1"
SOURCE_BYTES = 186_645_559
MEMBER = "HDFS.log"
COPIES_PER_BATCH = 10
BATCHES = 9
PART_BYTES = 128 * 1024**2
PREFIX = "hdfs-1b"
TELCO_KEY = "telco/network/telco_network.log"
DOWNLOAD_TIMEOUT = 300

Task = tuple[int, int, str, int]


class RepeatError(Exception):
    pass


def src_prefix() -> str:
    return f"{PREFIX}/src/"


def copy_key(batch: int, copy: int, part: int) -> str:
    return f"{PREFIX}/logs/batch={batch}/copy={copy:02d}/part-{part:05d}.gz"


def report_key(batch: int) -> str:
    return f"{PREFIX}/reports/batch={batch}.json"


def batch_copies(batch: int) -> range:
    if not 1 <= batch <= BATCHES:
        raise RepeatError(f"batch must be 1 to {BATCHES}, not {batch}")
    return range((batch - 1) * COPIES_PER_BATCH, batch * COPIES_PER_BATCH)


def shift_lines(data: bytes, days: int) -> bytes:
    shifted: dict[bytes, bytes] = {}

    def shift(line: bytes) -> bytes:
        head = line[:6]
        if len(head) < 6 or not head.isdigit():
            return line
        if head not in shifted:
            d = date(2000 + int(head[:2]), int(head[2:4]), int(head[4:6])) + timedelta(days=days)
            shifted[head] = d.strftime("%y%m%d").encode()
        return shifted[head] + line[6:]

    return b"\n".join(shift(line) for line in data.split(b"\n"))


def split_parts(lines: Iterable[bytes], part_bytes: int = PART_BYTES) -> Iterator[bytes]:
    buf, size = [], 0
    for line in lines:
        buf.append(line)
        size += len(line)
        if size >= part_bytes:
            yield b"".join(buf)
            buf, size = [], 0
    if buf:
        yield b"".join(buf)


def count_lines(data: bytes) -> int:
    return data.count(b"\n") + (1 if data and not data.endswith(b"\n") else 0)


def write_source(
    s3: Any, bucket: str, member: Iterable[bytes], sha256: str, source: str = SOURCE_URL
) -> list[dict[str, Any]]:
    parts = []
    for i, data in enumerate(split_parts(member), start=1):
        key = f"{src_prefix()}part-{i:05d}.gz"
        s3.put_object(Bucket=bucket, Key=key, Body=gzip.compress(data, compresslevel=6))
        parts.append({"key": key, "lines": count_lines(data), "bytes": len(data)})
    index = {"source": source, "sha256": sha256, "parts": parts}
    s3.put_object(Bucket=bucket, Key=f"{src_prefix()}_parts.json", Body=json.dumps(index).encode())
    return parts


def read_source(s3: Any, bucket: str) -> list[dict[str, Any]] | None:
    try:
        body = s3.get_object(Bucket=bucket, Key=f"{src_prefix()}_parts.json")["Body"].read()
    except s3.exceptions.NoSuchKey:
        return None
    return list(json.loads(body)["parts"])


def download(s3: Any, url: str, path: str) -> str:
    if url.startswith("s3://"):
        bucket, _, key = url.removeprefix("s3://").partition("/")
        s3.download_file(bucket, key, path)
    else:
        with urllib.request.urlopen(url, timeout=DOWNLOAD_TIMEOUT) as resp, open(path, "wb") as out:  # noqa: S310
            while chunk := resp.read(8 * 1024**2):
                out.write(chunk)
    digest = hashlib.sha256()
    with open(path, "rb") as f:
        while chunk := f.read(8 * 1024**2):
            digest.update(chunk)
    if (size := os.path.getsize(path)) != SOURCE_BYTES:
        raise RepeatError(f"{url} gave {size} bytes, not {SOURCE_BYTES}")
    return digest.hexdigest()


def member_lines(path: str) -> Iterator[bytes]:
    with zipfile.ZipFile(path) as z, z.open(MEMBER) as f:
        yield from f


def copy_part(s3: Any, bucket: str, task: Task) -> dict[str, int]:
    batch, copy, src_key, part = task
    data = gzip.decompress(s3.get_object(Bucket=bucket, Key=src_key)["Body"].read())
    out = shift_lines(data, copy)
    body = gzip.compress(out, compresslevel=6)
    s3.put_object(Bucket=bucket, Key=copy_key(batch, copy, part), Body=body)
    return {"lines": count_lines(out), "bytes": len(out)}


def plan_tasks(batch: int, parts: list[dict[str, Any]]) -> list[Task]:
    numbered = list(enumerate(parts, start=1))
    return [(batch, k, p["key"], i) for k in batch_copies(batch) for i, p in numbered]


Runner = Callable[[list[Task]], list[dict[str, int]]]


def repeat_batch(
    s3: Any, bucket: str, batch: int, run_tasks: Runner, source: str = SOURCE_URL
) -> dict[str, Any]:
    started = time.monotonic()
    parts = read_source(s3, bucket)
    if parts is None:
        sha = download(s3, source, "/tmp/HDFS_v1.zip")
        parts = write_source(s3, bucket, member_lines("/tmp/HDFS_v1.zip"), sha, source)
    results = run_tasks(plan_tasks(batch, parts))
    report = {
        "batch": batch,
        "copies": list(batch_copies(batch)),
        "files": len(results),
        "lines": sum(r["lines"] for r in results),
        "bytes": sum(r["bytes"] for r in results),
        "seconds": round(time.monotonic() - started, 1),
    }
    s3.put_object(Bucket=bucket, Key=report_key(batch), Body=json.dumps(report).encode())
    return report


def parse_args(argv: list[str]) -> argparse.Namespace:
    p = argparse.ArgumentParser()
    p.add_argument("--bucket", required=True)
    p.add_argument("--batch", type=int, default=0)
    p.add_argument("--telco", action="store_true")
    p.add_argument("--source", default=SOURCE_URL)
    args, _ = p.parse_known_args(argv)
    return args


def write_telco_log(s3: Any, bucket: str, folder: Path) -> dict[str, Any]:
    log = next(p for p in write_telco(folder) if p.suffix == ".log")
    body = log.read_bytes()
    s3.put_object(Bucket=bucket, Key=TELCO_KEY, Body=body)
    return {"key": TELCO_KEY, "lines": count_lines(body), "bytes": len(body)}


def main(argv: list[str], s3: Any) -> dict[str, Any]:
    args = parse_args(argv)
    if args.telco:
        return write_telco_log(s3, args.bucket, Path("/tmp/telco"))
    sc = SparkSession.builder.appName("ceap-logs-repeat").getOrCreate().sparkContext
    bucket = args.bucket

    def on_executor(task: Task) -> dict[str, int]:
        return copy_part(boto3.client("s3"), bucket, task)

    def run_tasks(tasks: list[Task]) -> list[dict[str, int]]:
        return list(sc.parallelize(tasks, len(tasks)).map(on_executor).collect())

    report = repeat_batch(s3, bucket, args.batch, run_tasks, args.source)
    print(json.dumps(report))
    return report
