import hashlib
import unicodedata
from typing import Any, Protocol

from pyspark.sql import Column, DataFrame, SparkSession
from pyspark.sql import functions as sf
from pyspark.sql import types as st

from ceap_jobs.personal.detect import SAMPLE, Finding, detect

HASH_SUFFIX = "__h"
BLOCK = 64
VECTORIZED = "read.parquet.vectorization.enabled"
FINDINGS_SCHEMA = st.StructType(
    [
        st.StructField("dataset_id", st.StringType(), False),
        st.StructField("dataset_version", st.IntegerType(), False),
        st.StructField("column_name", st.StringType(), False),
        st.StructField("kind", st.StringType(), False),
        st.StructField("reason", st.StringType(), False),
        st.StructField("normaliser", st.StringType(), False),
    ]
)


class SecretReader(Protocol):
    def get_secret_value(self, **kwargs: Any) -> Any: ...


def read_key(secrets: SecretReader, name: str) -> bytes:
    return str(secrets.get_secret_value(SecretId=name)["SecretString"]).encode()


def find_personal(df: DataFrame) -> list[Finding]:
    names = [n for n in df.columns if not n.startswith("_")]
    if not names:
        return []
    rows = df.select(*[sf.col(f"`{n}`").cast("string").alias(n) for n in names]).limit(SAMPLE)
    sample = rows.collect()
    found = []
    for name in names:
        finding = detect(name, [str(r[name]) for r in sample if r[name] is not None])
        if finding:
            found.append(finding)
    return found


def build_accent_map() -> tuple[str, str]:
    accented, plain = [], []
    for code in [*range(0xC0, 0x250), *range(0x1E00, 0x1F00)]:
        c = chr(code).lower()
        base = "".join(x for x in unicodedata.normalize("NFD", c) if not unicodedata.combining(x))
        if len(c) == 1 and c != base and len(base) == 1 and base.isascii() and c not in accented:
            accented.append(c)
            plain.append(base)
    return "".join(accented), "".join(plain)


ACCENTED, PLAIN = build_accent_map()


def normalise_column(kind: str, col: Column) -> Column:
    trimmed = sf.regexp_replace(col, r"(?U)^\s+|\s+$", "")
    digits = sf.regexp_replace(col, r"\D", "")
    if kind == "phone":
        return sf.when(
            digits.startswith("0"), sf.concat(sf.lit("84"), digits.substr(2, 64))
        ).otherwise(digits)
    if kind in ("citizen_id", "birth_code", "card_number"):
        return digits
    if kind == "account_number":
        return sf.upper(sf.regexp_replace(col, r"(?U)\s+", ""))
    text = sf.lower(trimmed)
    if kind == "name":
        text = sf.translate(sf.replace(text, sf.lit("đ"), sf.lit("d")), ACCENTED, PLAIN)
    return sf.regexp_replace(text, r"(?U)\s+", " ")


def pad_key(key: bytes, pad: int) -> str:
    block = hashlib.sha256(key).digest() if len(key) > BLOCK else key
    return bytes(b ^ pad for b in block.ljust(BLOCK, b"\0")).hex()


def hash_column(key: bytes, kind: str, col: Column) -> Column:
    message = sf.encode(normalise_column(kind, col), "UTF-8")
    inner = sf.unhex(sf.sha2(sf.concat(sf.unhex(sf.lit(pad_key(key, 0x36))), message), 256))
    return sf.sha2(sf.concat(sf.unhex(sf.lit(pad_key(key, 0x5C))), inner), 256)


def replace_with_hashes(df: DataFrame, found: list[Finding], key: bytes) -> DataFrame:
    for f in found:
        raw = sf.col(f"`{f.column}`").cast("string")
        df = df.withColumn(f.column + HASH_SUFFIX, hash_column(key, f.kind, raw)).drop(f.column)
    return df


def collect_values(df: DataFrame, found: list[Finding], key: bytes, version: int) -> DataFrame:
    parts = []
    for f in found:
        raw = sf.col(f"`{f.column}`").cast("string")
        parts.append(
            df.where(raw.isNotNull()).select(
                sf.lit(f.column).alias("column_name"),
                sf.lit(f.kind).alias("kind"),
                sf.lit(f.normaliser).alias("normaliser"),
                hash_column(key, f.kind, raw).alias("hash"),
                raw.alias("value"),
                sf.lit(version).cast("int").alias("_dataset_version"),
            )
        )
    first, *rest = parts
    for part in rest:
        first = first.unionByName(part)
    return first.distinct()


def create_empty(df: DataFrame, table: str, partition: str) -> None:
    if df.sparkSession.catalog.tableExists(table):
        return
    (
        df.limit(0)
        .writeTo(table)
        .using("iceberg")
        .partitionedBy(sf.col(partition))
        .tableProperty(VECTORIZED, "false")
        .create()
    )


def write_values(values: DataFrame, table: str, version: int) -> None:
    spark = values.sparkSession
    create_empty(values, table, "_dataset_version")
    spark.sql(f"DELETE FROM {table} WHERE _dataset_version = {int(version)}")
    values.writeTo(table).append()


def write_findings(
    df: DataFrame, found: list[Finding], dataset: str, version: int, table: str
) -> None:
    spark = df.sparkSession
    rows = [(dataset, version, f.column, f.kind, f.reason, f.normaliser) for f in found]
    findings = build_findings(spark, rows)
    create_empty(findings, table, "dataset_id")
    spark.sql(
        f"DELETE FROM {table} WHERE dataset_id = '{dataset}' AND dataset_version = {int(version)}"
    )
    if rows:
        findings.writeTo(table).append()


def build_findings(spark: SparkSession, rows: list[tuple[Any, ...]]) -> DataFrame:
    if not rows:
        return spark.createDataFrame(spark.sparkContext.emptyRDD(), FINDINGS_SCHEMA)
    return spark.createDataFrame(rows, FINDINGS_SCHEMA).coalesce(1)
