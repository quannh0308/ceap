import argparse
import csv
import operator
import re
from datetime import UTC, date, datetime
from functools import reduce
from typing import Literal

from pyspark.sql import Column, DataFrame, SparkSession
from pyspark.sql import functions as sf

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

SourceFormat = Literal["csv", "parquet"]
TYPE_ORDER = ["bigint", "double", "timestamp", "boolean"]
NAMESPACE = "ceap"
REPLACEMENT_CHAR = "\ufffd"
MULTILINE_MAX_BYTES = 512 * 1024 * 1024
NUMBER = re.compile(r"^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$")


class IngestError(Exception):
    pass


def read_header(spark: SparkSession, uri: str) -> list[str]:
    first = spark.read.text(uri).first()
    if first is None or not str(first[0]).strip():
        raise IngestError("no header row: the file is empty")
    names = next(csv.reader([str(first[0])]))
    if any(not name.strip() or NUMBER.match(name.strip()) for name in names):
        raise IngestError("no header row: the first line has empty or numeric column names")
    return names


def read_source(spark: SparkSession, uri: str, fmt: SourceFormat) -> DataFrame:
    if fmt == "parquet":
        return spark.read.parquet(uri)
    names = read_header(spark, uri)
    reader = spark.read.option("header", "true").option("encoding", "UTF-8").option("escape", '"')
    if measure_bytes(spark, uri) <= MULTILINE_MAX_BYTES:
        reader = reader.option("multiLine", "true")
    return reader.csv(uri).toDF(*names)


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


def infer_column_types(df: DataFrame) -> dict[str, str]:
    checks: list[Column] = []
    for name in df.columns:
        value = sf.trim(sf.col(f"`{name}`"))
        present = value.isNotNull() & (value != "")
        checks.append(sf.sum(present.cast("long")).alias(f"{name}|present"))
        for kind in TYPE_ORDER:
            failed = present & sf.expr(f"try_cast(trim(`{name}`) AS {kind})").isNull()
            checks.append(sf.sum(failed.cast("long")).alias(f"{name}|{kind}"))
    counts = df.agg(*checks).first() if df.columns else None
    stats = counts.asDict() if counts else {}
    return {name: pick_type(name, stats) for name in df.columns}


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
    df: DataFrame, version: int, ingest_day: date, source_file: str
) -> DataFrame:
    return df.select(
        "*",
        sf.lit(ingest_day).cast("date").alias("_ingest_day"),
        sf.lit(version).cast("int").alias("_dataset_version"),
        sf.lit(source_file).alias("_source_file"),
    )


def write_dataset(df: DataFrame, table: str, version: int) -> int:
    spark = df.sparkSession
    if not spark.catalog.tableExists(table):
        (
            df.limit(0)
            .writeTo(table)
            .using("iceberg")
            .partitionedBy(sf.col("_ingest_day"))
            .tableProperty("write.spark.accept-any-schema", "true")
            .create()
        )
    spark.sql(f"DELETE FROM {table} WHERE _dataset_version = {int(version)}")
    df.writeTo(table).option("mergeSchema", "true").append()
    return spark.table(table).where(sf.col("_dataset_version") == version).count()


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-ingest")
    parser.add_argument("--dataset_id", type=check_dataset_id, required=True)
    parser.add_argument("--dataset_version", type=int, required=True)
    parser.add_argument("--source_uri", required=True)
    parser.add_argument("--format", choices=["csv", "parquet"], required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    parser.add_argument("--personal_catalog", default="personal")
    parser.add_argument("--personal_catalog_id")
    parser.add_argument("--personal_key_name")
    args, _ = parser.parse_known_args(argv)
    return args


def split_personal(
    df: DataFrame, args: argparse.Namespace, secrets: SecretReader | None
) -> DataFrame:
    if not args.personal_key_name:
        return df
    if secrets is None:
        raise IngestError("no Secrets Manager client for the personal key")
    found = find_personal(df)
    table = f"{args.catalog}.{NAMESPACE}.personal_columns"
    write_findings(df, found, args.dataset_id, args.dataset_version, table)
    if not found:
        return df
    key = read_key(secrets, args.personal_key_name)
    values = collect_values(df, found, key, args.dataset_version)
    target = f"{args.personal_catalog}.{NAMESPACE}.ds_{args.dataset_id}"
    write_values(values, target, args.dataset_version)
    return replace_with_hashes(df, found, key)


def main(argv: list[str], secrets: SecretReader | None = None) -> int:
    args = parse_args(argv)
    catalog = Catalog(args.catalog, args.catalog_id, args.warehouse)
    personal = Catalog(args.personal_catalog, args.personal_catalog_id, args.warehouse)
    spark = build_session("ceap-ingest", catalog, personal)
    df = read_source(spark, args.source_uri, args.format)
    df = df.toDF(*normalize_column_names(df.columns))
    if args.format == "csv":
        check_encoding(df)
    df = split_personal(df, args, secrets)
    if args.format == "csv":
        df = apply_column_types(df, infer_column_types(df))
    if df.limit(1).count() == 0:
        raise IngestError("the file has no data rows")
    today = datetime.now(UTC).date()
    df = add_ingest_columns(df, args.dataset_version, today, args.source_uri)
    table = f"{args.catalog}.{NAMESPACE}.ds_{args.dataset_id}"
    return write_dataset(df, table, args.dataset_version)
