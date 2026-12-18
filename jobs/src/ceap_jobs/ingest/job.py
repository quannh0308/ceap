import argparse
import json
import operator
import re
from collections.abc import Callable
from dataclasses import dataclass
from datetime import UTC, date, datetime
from functools import reduce
from typing import Any, Protocol

from pyspark import StorageLevel
from pyspark.sql import Column, DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.ingest.runs import thin_samples, write_sketches
from ceap_jobs.ingest.sample import (
    ROW_ID,
    TimeRule,
    choose_time_rule,
    identify_rows,
    take_stratified,
    take_uniform,
    truncate,
)
from ceap_jobs.ingest.union import (
    Group,
    IngestError,
    Manifest,
    SourceFormat,
    group_files,
    pick_types,
    read_manifest,
    schemas_report,
    union_frames,
)
from ceap_jobs.names import check_dataset_id
from ceap_jobs.personal.split import (
    SecretReader,
    collect_values,
    find_personal,
    read_key,
    replace_with_hashes,
    write_findings,
    write_values,
)
from ceap_jobs.session import Catalog, build_session

TYPE_ORDER = ["bigint", "double", "timestamp", "boolean"]
NAMESPACE = "ceap"
REPLACEMENT_CHAR = "\ufffd"
MULTILINE_MAX_BYTES = 512 * 1024 * 1024
SOURCE_FILE = "_source_file"
METRICS_COLUMNS = 1000
TARGET_FILE_BYTES = 512 * 1024 * 1024
__all__ = ["IngestError", "main"]


class ObjectStore(Protocol):
    def get_object(self, **kwargs: Any) -> Any: ...
    def put_object(self, **kwargs: Any) -> Any: ...


def split_uri(uri: str) -> tuple[str, str]:
    bucket, _, key = uri.removeprefix("s3://").partition("/")
    return bucket, key


def read_object(s3: ObjectStore | None, uri: str) -> str:
    if s3 is None:
        raise IngestError("no S3 client to read " + uri)
    bucket, key = split_uri(uri)
    return str(s3.get_object(Bucket=bucket, Key=key)["Body"].read().decode())


def write_object(s3: ObjectStore, uri: str, body: str) -> None:
    bucket, key = split_uri(uri)
    s3.put_object(Bucket=bucket, Key=key, Body=body.encode(), ContentType="application/json")


def resolve_input(args: argparse.Namespace, read_text: Callable[[str], str]) -> Manifest:
    if args.manifest_uri:
        return read_manifest(read_text, args.manifest_uri)
    if not args.source_uri or not args.format:
        raise IngestError("ingest needs --manifest_uri, or --source_uri with --format")
    return Manifest([args.source_uri], args.format)


def read_group(
    spark: SparkSession, g: Group, fmt: SourceFormat, args: argparse.Namespace
) -> DataFrame:
    if fmt == "parquet":
        df = spark.read.parquet(*g.files)
        g.columns = list(df.columns)
        names = normalize_column_names(g.columns)
        out = df.select(
            *[sf.col(f"`{raw}`").alias(n) for raw, n in zip(g.columns, names, strict=True)],
            sf.col("_metadata.file_path").alias(SOURCE_FILE),
            sf.col("_metadata.row_index").alias("_row_index"),
        )
        identity = [sf.col(SOURCE_FILE), sf.col("_row_index")]
        out = identify_rows(out, args.dataset_id, args.dataset_version, identity)
        return out.drop("_row_index")
    g.columns = json.loads(g.schema)
    names = normalize_column_names(g.columns)
    reader = spark.read.option("header", "true").option("encoding", "UTF-8").option("escape", '"')
    if sum(measure_bytes(spark, f) for f in g.files) <= MULTILINE_MAX_BYTES:
        reader = reader.option("multiLine", "true")
    raw = reader.csv(g.files)
    out = raw.select("*", sf.col("_metadata.file_path").alias(SOURCE_FILE)).toDF(
        *names, SOURCE_FILE
    )
    values = [sf.col(f"`{n}`") for n in names]
    return identify_rows(out, args.dataset_id, args.dataset_version, values)


def read_source(spark: SparkSession, uri: str, fmt: SourceFormat) -> DataFrame:
    args = argparse.Namespace(dataset_id="source", dataset_version=1)
    df, _ = read_files(spark, Manifest([uri], fmt), args)
    return df.drop(ROW_ID, SOURCE_FILE)


def read_files(
    spark: SparkSession, m: Manifest, args: argparse.Namespace
) -> tuple[DataFrame, list[Group]]:
    groups = group_files(spark, m.files, m.format)
    frames = [read_group(spark, g, m.format, args) for g in groups]
    return union_frames(frames, pick_types(frames)), groups


def measure_bytes(spark: SparkSession, uri: str) -> int:
    jvm = spark.sparkContext._jvm
    if jvm is None:
        raise IngestError("no JVM in the Spark session")
    path = jvm.org.apache.hadoop.fs.Path(uri)
    conf = spark.sparkContext._jsc.hadoopConfiguration()
    return int(path.getFileSystem(conf).getContentSummary(path).getLength())


def normalize_column_names(names: list[str]) -> list[str]:
    taken: set[str] = set()
    result = []
    for raw in names:
        base = convert_to_snake_case(raw)
        name, n = base, 1
        while name in taken:
            n += 1
            name = f"{base}_{n}"
        taken.add(name)
        result.append(name)
    return result


def convert_to_snake_case(raw: str) -> str:
    text = re.sub(r"([A-Z]+)([A-Z][a-z])", r"\1_\2", raw.strip())
    text = re.sub(r"([a-z0-9])([A-Z])", r"\1_\2", text).lower()
    text = re.sub(r"[^a-z0-9]+", "_", text).strip("_")
    if not text:
        return "column"
    return f"c_{text}" if text[0].isdigit() else text


def data_columns(df: DataFrame) -> list[str]:
    return [n for n in df.columns if not n.startswith("_")]


def infer_column_types(df: DataFrame) -> dict[str, str]:
    checks: list[Column] = []
    for name in data_columns(df):
        value = sf.trim(sf.col(f"`{name}`"))
        present = value.isNotNull() & (value != "")
        checks.append(sf.sum(present.cast("long")).alias(f"{name}|present"))
        for kind in TYPE_ORDER:
            failed = present & sf.expr(f"try_cast(trim(`{name}`) AS {kind})").isNull()
            checks.append(sf.sum(failed.cast("long")).alias(f"{name}|{kind}"))
    counts = df.agg(*checks).first() if checks else None
    stats = counts.asDict() if counts else {}
    return {name: pick_type(name, stats) for name in data_columns(df)}


def pick_type(name: str, stats: dict[str, int | None]) -> str:
    if not stats.get(f"{name}|present"):
        return "string"
    for kind in TYPE_ORDER:
        if not stats.get(f"{name}|{kind}"):
            return kind
    return "string"


def apply_column_types(df: DataFrame, types: dict[str, str]) -> DataFrame:
    columns = []
    for name in df.columns:
        if name not in types:
            columns.append(sf.col(f"`{name}`"))
            continue
        value = sf.trim(sf.col(f"`{name}`"))
        empty = value.isNull() | (value == "")
        typed = sf.when(empty, sf.lit(None)).otherwise(
            sf.expr(f"try_cast(trim(`{name}`) AS {types[name]})")
        )
        columns.append(typed.cast(types[name]).alias(name))
    return df.select(*columns)


def check_encoding(df: DataFrame) -> None:
    strings = [sf.col(f"`{n}`") for n, kind in df.dtypes if kind == "string"]
    if not strings:
        return
    bad = reduce(
        operator.or_, [sf.coalesce(c.contains(REPLACEMENT_CHAR), sf.lit(False)) for c in strings]
    )
    if df.filter(bad).limit(1).count():
        raise IngestError("the file is not valid UTF-8")


def add_ingest_columns(
    df: DataFrame,
    version: int,
    ingest_day: date,
    source_file: str | None = None,
    run: int | None = None,
) -> DataFrame:
    added = [
        sf.lit(ingest_day).cast("date").alias("_ingest_day"),
        sf.lit(version).cast("int").alias("_dataset_version"),
    ]
    if run is not None:
        added.append(sf.lit(run).cast("int").alias("_run"))
    if source_file is not None:
        added.append(sf.lit(source_file).alias(SOURCE_FILE))
    return df.select("*", *added)


NO_TIME = TimeRule(None, None, "")


def partition_columns(rule: TimeRule, append: bool = False) -> list[Column]:
    head = [sf.col("_dataset_version"), *([sf.col("_run")] if append else [])]
    if rule.column is None or rule.grain is None:
        return [*head, sf.col("_ingest_day")]
    transform = {"day": sf.days, "month": sf.months, "year": sf.years}[rule.grain]
    return [*head, transform(sf.col(f"`{rule.column}`"))]


def run_filter(version: int, run: int | None) -> str:
    where = f"_dataset_version = {int(version)}"
    return where if run is None else f"{where} AND _run = {int(run)}"


def table_properties(rule: TimeRule, distribution: str | None) -> dict[str, str]:
    mode = distribution or ("hash" if rule.grain == "day" else "none")
    return {
        "write.spark.accept-any-schema": "true",
        "write.metadata.metrics.max-inferred-column-defaults": str(METRICS_COLUMNS),
        "write.target-file-size-bytes": str(TARGET_FILE_BYTES),
        "write.distribution-mode": mode,
        "write.spark.fanout.enabled": "true" if mode == "none" else "false",
    }


def create_table(df: DataFrame, table: str, rule: TimeRule, distribution: str | None) -> None:
    append = "_run" in df.columns
    writer = (
        df.limit(0).writeTo(table).using("iceberg").partitionedBy(*partition_columns(rule, append))
    )
    for key, value in table_properties(rule, distribution).items():
        writer = writer.tableProperty(key, value)
    writer.create()


def write_dataset(
    df: DataFrame,
    table: str,
    version: int,
    rule: TimeRule = NO_TIME,
    distribution: str | None = None,
    run: int | None = None,
) -> int:
    spark = df.sparkSession
    if not spark.catalog.tableExists(table):
        create_table(df, table, rule, distribution)
    else:
        known = [c for c in spark.table(table).columns if c in df.columns]
        df = df.select(*known, *[c for c in df.columns if c not in known])
    where = run_filter(version, run)
    spark.sql(f"DELETE FROM {table} WHERE {where}")
    writer = df.writeTo(table).option("mergeSchema", "true")
    if distribution:
        writer = writer.option("distribution-mode", distribution)
        writer = writer.option("fanout-enabled", str(distribution == "none").lower())
    writer.append()
    return spark.table(table).where(where).count()


def write_sample(sample: DataFrame, table: str, version: int, run: int | None = None) -> int:
    spark = sample.sparkSession
    if not spark.catalog.tableExists(table):
        parts = [sf.col("_dataset_version"), *([sf.col("_run")] if run is not None else [])]
        (
            sample.limit(0)
            .writeTo(table)
            .using("iceberg")
            .partitionedBy(*parts)
            .tableProperty("write.spark.accept-any-schema", "true")
            .create()
        )
    where = run_filter(version, run)
    spark.sql(f"DELETE FROM {table} WHERE {where}")
    sample.writeTo(table).option("mergeSchema", "true").append()
    return spark.table(table).where(where).count()


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-ingest")
    parser.add_argument("--dataset_id", type=check_dataset_id, required=True)
    parser.add_argument("--dataset_version", type=int, required=True)
    parser.add_argument("--source_uri")
    parser.add_argument("--manifest_uri")
    parser.add_argument("--format", choices=["csv", "parquet"])
    parser.add_argument("--schemas_uri")
    parser.add_argument("--distribution_mode", choices=["none", "hash"])
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    parser.add_argument("--personal_catalog", default="personal")
    parser.add_argument("--personal_catalog_id")
    parser.add_argument("--personal_key_name")
    parser.add_argument("--run", default="none")
    parser.add_argument("--skip_detect", default="")
    args, _ = parser.parse_known_args(argv)
    if args.manifest_uri in ("", "none"):
        args.manifest_uri = None
    args.run = None if args.run in ("", "none") else int(args.run)
    args.skip_detect = [c for c in str(args.skip_detect).split(",") if c and c != "none"]
    return args


def split_personal(
    df: DataFrame, sample: DataFrame, args: argparse.Namespace, secrets: SecretReader | None
) -> tuple[DataFrame, DataFrame]:
    if not args.personal_key_name:
        return df, sample
    if secrets is None:
        raise IngestError("no Secrets Manager client for the personal key")
    found = find_personal(sample.drop(*getattr(args, "skip_detect", [])))
    table = f"{args.catalog}.{NAMESPACE}.personal_columns"
    write_findings(df, found, args.dataset_id, args.dataset_version, table)
    if not found:
        return df, sample
    key = read_key(secrets, args.personal_key_name)
    values = collect_values(df, found, key, args.dataset_version)
    target = f"{args.personal_catalog}.{NAMESPACE}.ds_{args.dataset_id}"
    write_values(values, target, args.dataset_version)
    return replace_with_hashes(df, found, key), replace_with_hashes(sample, found, key)


@dataclass
class Report:
    groups: list[Group]
    rows: int = 0
    bytes: int = 0
    sample_rows: int = 0
    rule: TimeRule | None = None

    def to_json(self) -> str:
        rule = self.rule or TimeRule(None, None, "")
        body = {
            "groups": schemas_report(self.groups),
            "rows": self.rows,
            "bytes": self.bytes,
            "sampleRows": self.sample_rows,
            "partition": {"column": rule.column, "grain": rule.grain, "reason": rule.reason},
        }
        return json.dumps(body)


def type_csv(df: DataFrame, uniform: DataFrame) -> tuple[DataFrame, DataFrame]:
    check_encoding(df)
    types = infer_column_types(df)
    return apply_column_types(df, types), apply_column_types(uniform, types)


def ingest(
    spark: SparkSession, m: Manifest, args: argparse.Namespace, secrets: SecretReader | None
) -> Report:
    df, groups = read_files(spark, m, args)
    df = df.persist(StorageLevel.MEMORY_AND_DISK)
    report = Report(groups, rows=int(df.count()))
    if report.rows == 0:
        raise IngestError("the file has no data rows")
    report.bytes = sum(measure_bytes(spark, f) for f in m.files)
    uniform = take_uniform(df, report.rows)
    df, uniform = split_personal(df, uniform, args, secrets)
    if m.format == "csv":
        df, uniform = type_csv(df, uniform)
    report.rule = choose_time_rule(uniform, report.bytes)
    column, grain = report.rule.column, report.rule.grain
    stratum = truncate(sf.col(f"`{column}`"), grain) if column and grain else sf.lit("")
    sample = take_stratified(df, stratum, report.rows)
    today = datetime.now(UTC).date()
    table = f"{args.catalog}.{NAMESPACE}.ds_{args.dataset_id}"
    run = getattr(args, "run", None)
    full = add_ingest_columns(df.drop(ROW_ID), args.dataset_version, today, run=run)
    version, mode = args.dataset_version, args.distribution_mode
    report.rows = write_dataset(full, table, version, report.rule, mode, run)

    picked = add_ingest_columns(sample.drop(ROW_ID), version, today, run=run)
    report.sample_rows = write_sample(picked, f"{table}__sample", version, run)
    if run is not None:
        write_sketches(full, table, run)
        thin_samples(spark, f"{table}__sample", version)
    df.unpersist()
    return report


def main(
    argv: list[str], secrets: SecretReader | None = None, s3: ObjectStore | None = None
) -> int:
    args = parse_args(argv)
    catalog = Catalog(args.catalog, args.catalog_id, args.warehouse)
    personal = Catalog(args.personal_catalog, args.personal_catalog_id, args.warehouse)
    spark = build_session("ceap-ingest", catalog, personal)
    report = ingest(spark, resolve_input(args, lambda uri: read_object(s3, uri)), args, secrets)
    if args.schemas_uri and s3 is not None:
        write_object(s3, args.schemas_uri, report.to_json())
    return report.rows
