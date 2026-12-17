import argparse
import json
import re
import time
from collections.abc import Callable, Iterable, Iterator
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass, field
from datetime import UTC, datetime
from functools import partial
from typing import Any

from pyspark import StorageLevel
from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf
from pyspark.sql import types as st

from ceap_jobs.logmine.formats import detect_format, parse_line
from ceap_jobs.logmine.masks import mask_line
from ceap_jobs.logmine.params import MAX_PARAMS, extract_params, hash_personal, rule_name
from ceap_jobs.logmine.sample import HASH_RANGE, RUN_CAP, SECOND_PASS_CAP, allocate, thresholds
from ceap_jobs.logmine.state import OTHER, dump_state, load_miner, template_id, templates
from ceap_jobs.names import check_dataset_id

TOP_KEYS = 20
OTHER_SHARE = 0.05
DATE_PART = re.compile(r"(\d{4}[-_/]?\d{2}[-_/]?\d{2}(T?\d{2,6})?|\.part-\d+|\.gz$)")

LINE_SCHEMA = st.StructType(
    [
        st.StructField("file", st.StringType(), False),
        st.StructField("offset", st.LongType(), False),
        st.StructField("source", st.StringType(), False),
        st.StructField("day", st.StringType(), False),
        st.StructField("event_time", st.TimestampType(), True),
        st.StructField("host", st.StringType(), True),
        st.StructField("level", st.StringType(), True),
        st.StructField("event", st.StringType(), True),
        st.StructField("fields", st.MapType(st.StringType(), st.StringType()), True),
        st.StructField("masked", st.StringType(), False),
        st.StructField("values", st.ArrayType(st.ArrayType(st.StringType())), False),
        st.StructField("template_id", st.StringType(), True),
    ]
)


class LogJobError(Exception):
    pass


@dataclass
class Store:
    read: Callable[[str], bytes | None]
    write: Callable[[str, bytes], None]


@dataclass
class Settings:
    dataset: str
    run: int
    staging: str
    state_uri: str
    key: bytes
    year: int
    time_field: str | None = None
    formats: dict[str, str] = field(default_factory=dict)


@dataclass
class Report:
    lines: int = 0
    first_matched: int = 0
    sample_lines: int = 0
    strata: int = 0
    mine_seconds: float = 0.0
    match_seconds: float = 0.0
    other_lines: int = 0
    templates: int = 0
    new_templates: int = 0
    formats: dict[str, str] = field(default_factory=dict)

    def to_json(self) -> str:
        share = self.other_lines / self.lines if self.lines else 0.0
        body = {**self.__dict__, "otherShare": round(share, 6), "secondPass": share > OTHER_SHARE}
        return json.dumps(body, sort_keys=True)


def source_name(uri: str, app: str | None) -> str:
    if app:
        return app
    name = uri.rsplit("/", 1)[-1].replace("__", "/")
    name = re.sub(r"[/_-]+\.", ".", DATE_PART.sub("", name))
    return name.strip("._-/") or "log"


def detect_formats(spark: SparkSession, files: list[str]) -> dict[str, str]:
    def head(f: str) -> tuple[str, str]:
        lines = [str(r) for r in spark.sparkContext.textFile(f).take(200)]
        return f, detect_format(lines)

    with ThreadPoolExecutor(max_workers=8) as pool:
        return dict(pool.map(head, files))


def read_lines(spark: SparkSession, files: list[str]) -> Any:
    sc = spark.sparkContext
    parts: list[Any] = []
    for f in files:
        rdd: Any = sc.newAPIHadoopFile(
            f,
            "org.apache.hadoop.mapreduce.lib.input.TextInputFormat",
            "org.apache.hadoop.io.LongWritable",
            "org.apache.hadoop.io.Text",
        )
        parts.append(rdd.map(partial(keep_file, f)))
    return sc.union(parts)


def keep_file(f: str, kv: tuple[int, str]) -> tuple[str, int, str]:
    return f, int(kv[0]), str(kv[1])


def parse_partition(
    rows: Iterable[tuple[str, int, str]], s: Settings, state: bytes | None
) -> Iterator[tuple[Any, ...]]:
    miner = load_miner(state)
    for file, offset, text in rows:
        if not text.strip():
            continue
        p = parse_line(text, s.formats.get(file, "plain"), s.year, s.time_field)
        masked, values = mask_line(p.content)
        hashed = hash_personal(values, s.key)
        when = p.time.astimezone(UTC).replace(tzinfo=None) if p.time else None
        day = when.date().isoformat() if when else "none"
        cluster = miner.match(masked, "fallback")
        tid = None if cluster is None else template_id(cluster)
        source = source_name(file, p.app)
        pairs = [[k, v] for k, v in hashed]
        yield (
            file,
            offset,
            source,
            day,
            when,
            p.host,
            p.level,
            p.event,
            p.fields,
            masked,
            pairs,
            tid,
        )


def rematch_partition(rows: Iterable[Any], state: bytes) -> Iterator[tuple[Any, ...]]:
    miner = load_miner(state)
    for r in rows:
        cluster = miner.match(r["masked"], "fallback")
        yield (*r[:-1], template_id(cluster))


def count_strata(df: DataFrame) -> dict[tuple[str, str], int]:
    rows = df.groupBy("source", "day").count().collect()
    return {(str(r["source"]), str(r["day"])): int(r["count"]) for r in rows}


def pick_sample(df: DataFrame, s: Settings, cap: int) -> list[str]:
    counts = count_strata(df)
    limits = thresholds(counts, cap)
    if not limits:
        return []
    spark = df.sparkSession
    rows = [(src, day, thr) for (src, day), thr in limits.items()]
    limit_df = spark.createDataFrame(rows, "source string, day string, thr long")
    seed = sf.xxhash64(sf.lit(s.dataset), sf.lit(s.run), sf.col("file"), sf.col("offset"))
    picked = (
        df.withColumn("h", sf.pmod(seed, sf.lit(HASH_RANGE)))
        .join(sf.broadcast(limit_df), ["source", "day"])
        .where(sf.col("h") < sf.col("thr"))
        .select("source", "day", "h", "file", "offset", "masked")
        .collect()
    )
    return cap_sample(picked, counts, cap)


def cap_sample(picked: list[Any], counts: dict[tuple[str, str], int], cap: int) -> list[str]:
    take = allocate(counts, cap)
    by_stratum: dict[tuple[str, str], list[Any]] = {}
    for r in picked:
        by_stratum.setdefault((r["source"], r["day"]), []).append(r)
    kept = []
    for stratum, rows in by_stratum.items():
        rows.sort(key=lambda r: (r["h"], r["file"], r["offset"]))
        kept.extend(rows[: take.get(stratum, 0)])
    kept.sort(key=lambda r: (r["file"], r["offset"]))
    return [str(r["masked"]) for r in kept]


def mine(miner: Any, lines: list[str]) -> float:
    started = time.monotonic()
    for text in lines:
        miner.add_log_message(text)
    return time.monotonic() - started


def match_lines(
    spark: SparkSession, files: list[str], s: Settings, state: bytes | None
) -> DataFrame:
    rdd = read_lines(spark, files).mapPartitions(lambda rows: parse_partition(rows, s, state))
    return spark.createDataFrame(rdd, LINE_SCHEMA)


def rematch(df: DataFrame, state: bytes) -> DataFrame:
    rdd = df.rdd.mapPartitions(lambda rows: rematch_partition(rows, state))
    return df.sparkSession.createDataFrame(rdd, LINE_SCHEMA)


def pick_keys(df: DataFrame) -> list[str]:
    keys = df.select(sf.explode(sf.map_keys("fields")).alias("k")).groupBy("k").count()
    rows = keys.orderBy(sf.desc("count"), "k").limit(TOP_KEYS).collect()
    return sorted(str(r["k"]) for r in rows)


def key_column(name: str) -> str:
    return "j_" + re.sub(r"[^a-z0-9]+", "_", name.lower()).strip("_")


def event_schema(keys: list[str]) -> st.StructType:
    base = [
        st.StructField("event_time", st.TimestampType(), True),
        st.StructField("source", st.StringType(), False),
        st.StructField("host", st.StringType(), True),
        st.StructField("level", st.StringType(), True),
        st.StructField("event_type", st.StringType(), False),
        st.StructField("template_id", st.StringType(), False),
    ]
    params = [st.StructField(f"param_{i}", st.StringType(), True) for i in range(1, 9)]
    extra = [st.StructField(key_column(k), st.StringType(), True) for k in keys]
    tail = [
        st.StructField("param_types", st.StringType(), True),
        st.StructField("extra", st.StringType(), True),
    ]
    return st.StructType(base + params + tail + extra)


def build_event(r: Any, texts: dict[str, str], keys: list[str]) -> tuple[Any, ...]:
    tid = r["template_id"] or OTHER
    template = texts.get(tid, "")
    params = (
        extract_params(template, r["masked"], [(k, v) for k, v in r["values"]]) if template else []
    )
    padded = [v for _, v in params] + [None] * (MAX_PARAMS - len(params))
    fields = dict(r["fields"] or {})
    known = [fields.pop(k, None) for k in keys]
    event_type = r["event"] or (rule_name(template) if template else OTHER)
    types = ",".join(k for k, _ in params) or None
    head = (r["event_time"], r["source"], r["host"], r["level"], event_type, tid)
    return (*head, *padded, types, json.dumps(fields, sort_keys=True) if fields else None, *known)


def to_events(df: DataFrame, texts: dict[str, str], keys: list[str]) -> DataFrame:
    rdd = df.rdd.map(lambda r: build_event(r, texts, keys))
    return df.sparkSession.createDataFrame(rdd, event_schema(keys))


def read_keys(store: Store, s: Settings, df: DataFrame) -> list[str]:
    raw = store.read(s.state_uri.rsplit("/", 1)[0] + "/columns.json")
    if raw is not None:
        return list(json.loads(raw)["keys"])
    return pick_keys(df)


def first_pass(spark: SparkSession, files: list[str], s: Settings, store: Store) -> Report:
    report = Report(formats=s.formats)
    state = store.read(s.state_uri)
    started = time.monotonic()
    lines = match_lines(spark, files, s, state).persist(StorageLevel.MEMORY_AND_DISK)
    report.lines = lines.count()
    unmatched = lines.where(sf.col("template_id").isNull())
    report.first_matched = report.lines - unmatched.count()
    miner = load_miner(state)
    before = len(templates(miner))
    sample = pick_sample(unmatched, s, RUN_CAP)
    report.sample_lines, report.strata = len(sample), len(count_strata(unmatched))
    report.mine_seconds = mine(miner, sample)
    new_state = dump_state(miner)
    done = lines.where(sf.col("template_id").isNotNull()).unionByName(rematch(unmatched, new_state))
    done = done.persist(StorageLevel.MEMORY_AND_DISK)
    texts = templates(miner)
    report.templates, report.new_templates = len(texts), len(texts) - before
    keys = read_keys(store, s, lines)
    write_outputs(done, texts, keys, s, store, new_state)
    report.other_lines = done.where(sf.col("template_id") == OTHER).count()
    report.match_seconds = time.monotonic() - started - report.mine_seconds
    lines.unpersist()
    done.unpersist()
    return report


def write_outputs(
    done: DataFrame, texts: dict[str, str], keys: list[str], s: Settings, store: Store, state: bytes
) -> None:
    matched = done.where(sf.col("template_id") != OTHER)
    other = done.where(sf.col("template_id") == OTHER)
    to_events(matched, texts, keys).write.mode("overwrite").parquet(s.staging + "events/")
    to_events(other, texts, keys).write.mode("overwrite").parquet(s.staging + "events_other/")
    other.write.mode("overwrite").parquet(s.staging + "other/")
    store.write(s.staging + "drain3.state", state)
    store.write(s.staging + "columns.json", json.dumps({"keys": keys}).encode())
    counts = {
        str(r["template_id"]): int(r["count"])
        for r in done.groupBy("template_id").count().collect()
    }
    body = {
        t: {"text": texts.get(t, OTHER), "count": counts.get(t, 0)}
        for t in sorted(set(texts) | set(counts))
    }
    store.write(s.staging + "templates.json", json.dumps(body, sort_keys=True).encode())
    write_events_manifest(store, s, counts.get(OTHER, 0) > 0)


def write_events_manifest(store: Store, s: Settings, has_other: bool) -> None:
    files = [s.staging + "events/"] + ([s.staging + "events_other/"] if has_other else [])
    body = {"files": files, "format": "parquet"}
    store.write(s.staging + "events.json", json.dumps(body).encode())


def second_pass(spark: SparkSession, s: Settings, store: Store) -> Report:
    state = store.read(s.staging + "drain3.state")
    keys = json.loads(store.read(s.staging + "columns.json") or b'{"keys": []}')["keys"]
    other = (
        spark.read.schema(LINE_SCHEMA)
        .parquet(s.staging + "other/")
        .persist(StorageLevel.MEMORY_AND_DISK)
    )
    report = Report(lines=other.count())
    miner = load_miner(state)
    before = len(templates(miner))
    sample = pick_sample(other, s, SECOND_PASS_CAP)
    report.sample_lines, report.strata = len(sample), len(count_strata(other))
    report.mine_seconds = mine(miner, sample)
    new_state = dump_state(miner)
    done = rematch(other, new_state).persist(StorageLevel.MEMORY_AND_DISK)
    texts = templates(miner)
    report.templates, report.new_templates = len(texts), len(texts) - before
    report.other_lines = done.where(sf.col("template_id") == OTHER).count()
    to_events(done, texts, keys).write.mode("overwrite").parquet(s.staging + "events_other/")
    store.write(s.staging + "drain3.state", new_state)
    old = json.loads(store.read(s.staging + "templates.json") or b"{}")
    counts = {
        str(r["template_id"]): int(r["count"])
        for r in done.groupBy("template_id").count().collect()
    }
    for t, text in texts.items():
        entry = old.setdefault(t, {"text": text, "count": 0})
        entry["text"] = text
        entry["count"] = entry["count"] + counts.get(t, 0)
    old[OTHER] = {"text": OTHER, "count": counts.get(OTHER, 0)}
    store.write(s.staging + "templates.json", json.dumps(old, sort_keys=True).encode())
    write_events_manifest(store, s, report.lines > 0)
    other.unpersist()
    done.unpersist()
    return report


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-logs")
    parser.add_argument("--dataset_id", type=check_dataset_id, required=True)
    parser.add_argument("--run", type=int, required=True)
    parser.add_argument("--input_uri", required=True)
    parser.add_argument("--staging_uri", required=True)
    parser.add_argument("--state_uri", required=True)
    parser.add_argument("--mode", choices=["first", "second"], default="first")
    parser.add_argument("--time_field")
    parser.add_argument("--personal_key_name")
    args, _ = parser.parse_known_args(argv)
    if args.time_field in ("", "none"):
        args.time_field = None
    return args


def run(spark: SparkSession, args: argparse.Namespace, store: Store, key: bytes) -> Report:
    staging = args.staging_uri if args.staging_uri.endswith("/") else args.staging_uri + "/"
    s = Settings(
        args.dataset_id,
        args.run,
        staging,
        args.state_uri,
        key,
        datetime.now(UTC).year,
        args.time_field,
    )
    if args.mode == "second":
        report = second_pass(spark, s, store)
        store.write(staging + "report2.json", report.to_json().encode())
        return report
    body = json.loads(store.read(args.input_uri) or b"{}")
    files = [str(f) for f in body.get("files") or []]
    if not files:
        raise LogJobError(f"the input {args.input_uri} lists no files")
    s.formats = detect_formats(spark, files)
    report = first_pass(spark, files, s, store)
    store.write(staging + "report.json", report.to_json().encode())
    return report


def main(argv: list[str], secrets: Any, s3: Any) -> int:
    args = parse_args(argv)
    if not args.personal_key_name:
        raise LogJobError("the log job needs --personal_key_name to hash IP addresses and emails")
    key = str(secrets.get_secret_value(SecretId=args.personal_key_name)["SecretString"]).encode()
    spark = (
        SparkSession.builder.appName("ceap-logs")
        .config("spark.sql.session.timeZone", "UTC")
        .config("spark.hadoop.mapreduce.fileoutputcommitter.marksuccessfuljobs", "false")
        .getOrCreate()
    )
    spark.sparkContext._jsc.hadoopConfiguration().set(
        "mapreduce.fileoutputcommitter.marksuccessfuljobs", "false"
    )
    report = run(spark, args, s3_store(s3), key)
    return report.lines


def s3_store(s3: Any) -> Store:
    def split(uri: str) -> tuple[str, str]:
        bucket, _, key = uri.removeprefix("s3://").partition("/")
        return bucket, key

    def read(uri: str) -> bytes | None:
        bucket, key = split(uri)
        try:
            return bytes(s3.get_object(Bucket=bucket, Key=key)["Body"].read())
        except s3.exceptions.NoSuchKey:
            return None

    def write(uri: str, body: bytes) -> None:
        bucket, key = split(uri)
        s3.put_object(Bucket=bucket, Key=key, Body=body)

    return Store(read, write)
