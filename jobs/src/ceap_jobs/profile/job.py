import argparse
import json
from dataclasses import dataclass, replace
from datetime import UTC, datetime
from typing import Any, Protocol

from pyspark.sql import Column, DataFrame, SparkSession, Window
from pyspark.sql import functions as sf
from pyspark.sql import types as st

from ceap_jobs.ingest.runs import SKETCH_SUFFIX, distinct_from_sketches
from ceap_jobs.names import check_dataset_id
from ceap_jobs.profile import kinds
from ceap_jobs.session import Catalog, build_session

NAMESPACE = "ceap"
TOP_VALUES = 10
NUMERIC_TYPES = ("tinyint", "smallint", "int", "bigint", "float", "double", "decimal")
TIME_TYPES = ("date", "timestamp")
BUCKETS = 20
CLIP = (0.01, 0.99)

PROFILE_SCHEMA = st.StructType(
    [
        st.StructField("dataset_id", st.StringType(), False),
        st.StructField("dataset_version", st.IntegerType(), False),
        st.StructField("column_name", st.StringType(), False),
        st.StructField("ordinal", st.IntegerType(), False),
        st.StructField("data_type", st.StringType(), False),
        st.StructField("row_count", st.LongType(), False),
        st.StructField("null_count", st.LongType(), False),
        st.StructField("non_null_count", st.LongType(), False),
        st.StructField("distinct_count", st.LongType(), False),
        st.StructField("min_value", st.StringType(), True),
        st.StructField("max_value", st.StringType(), True),
        st.StructField("mean", st.DoubleType(), True),
        st.StructField(
            "top_values",
            st.ArrayType(
                st.StructType(
                    [
                        st.StructField("value", st.StringType(), True),
                        st.StructField("count", st.LongType(), True),
                    ]
                )
            ),
            True,
        ),
        st.StructField("profiled_at", st.TimestampType(), False),
        st.StructField("histogram", st.StringType(), True),
        st.StructField("rows_per_day", st.StringType(), True),
        st.StructField("estimate_note", st.StringType(), True),
    ]
)
EXACT_ROWS = 20_000_000
EXACT_BYTES = 1 << 30
WEIGHT = "_sample_weight"
SAMPLE_SUFFIX = "__sample"


@dataclass(frozen=True)
class ColumnProfile:
    column_name: str
    data_type: str
    row_count: int
    null_count: int
    non_null_count: int
    distinct_count: int
    min_value: str | None
    max_value: str | None
    mean: float | None
    top_values: list[tuple[str, int]]
    histogram: str | None = None
    rows_per_day: str | None = None
    estimate_note: str | None = None


class ObjectWriter(Protocol):
    def put_object(self, **kwargs: Any) -> Any: ...


def profile_columns(
    df: DataFrame,
    top_from: DataFrame | None = None,
    weight: str | None = None,
    distinct: dict[str, int] | None = None,
) -> list[ColumnProfile]:
    kinds = [(name, kind) for name, kind in df.dtypes if not name.startswith("_")]
    aggs = [sf.count(sf.lit(1)).alias("rows")]
    for n, (name, kind) in enumerate(kinds):
        col = sf.col(f"`{name}`")
        known = None if distinct is None else sf.lit(distinct.get(name, 0))
        aggs += [
            sf.count(col).alias(f"nn{n}"),
            (sf.approx_count_distinct(col, rsd=0.01) if known is None else known).alias(f"d{n}"),
            sf.min(col).cast("string").alias(f"min{n}"),
            sf.max(col).cast("string").alias(f"max{n}"),
            (sf.avg(col) if kind.startswith(NUMERIC_TYPES) else sf.lit(None)).alias(f"mean{n}"),
        ]
    first = df.agg(*aggs).first()
    stats = first.asDict() if first else {}
    rows = int(stats.get("rows") or 0)
    top = find_top_values(top_from or df, [name for name, _ in kinds], weight)
    return [
        ColumnProfile(
            column_name=name,
            data_type=kind,
            row_count=rows,
            null_count=rows - int(stats[f"nn{n}"]),
            non_null_count=int(stats[f"nn{n}"]),
            distinct_count=int(stats[f"d{n}"]),
            min_value=stats[f"min{n}"],
            max_value=stats[f"max{n}"],
            mean=None if stats[f"mean{n}"] is None else float(stats[f"mean{n}"]),
            top_values=top[n],
        )
        for n, (name, kind) in enumerate(kinds)
    ]


def count_of(weight: str | None) -> Column:
    return sf.round(sf.sum(weight)).cast("long") if weight else sf.count(sf.lit(1))


def find_top_values(
    df: DataFrame, names: list[str], weight: str | None = None
) -> list[list[tuple[str, int]]]:
    if not names:
        return []
    w = sf.col(weight) if weight else sf.lit(1.0)
    cells = [
        sf.struct(
            sf.lit(n).alias("i"),
            sf.col(f"`{name}`").cast("string").alias("value"),
            w.alias("w"),
        )
        for n, name in enumerate(names)
    ]
    stacked = df.select(sf.explode(sf.array(*cells)).alias("cell")).select("cell.*")
    counted = stacked.where(sf.col("value").isNotNull()).groupBy("i", "value")
    counts = counted.agg(count_of("w" if weight else None).alias("count"))
    rank = Window.partitionBy("i").orderBy(sf.desc("count"), sf.asc("value"))
    ranked = counts.withColumn("rank", sf.row_number().over(rank)).where(
        sf.col("rank") <= TOP_VALUES
    )
    top: list[list[tuple[str, int]]] = [[] for _ in names]
    for row in ranked.orderBy("i", "rank").collect():
        top[int(row["i"])].append((str(row["value"]), int(row["count"])))
    return top


def add_charts(
    df: DataFrame, profiles: list[ColumnProfile], weight: str | None = None
) -> list[ColumnProfile]:
    numeric = [p.column_name for p in profiles if p.data_type.startswith(NUMERIC_TYPES)]
    times = [p.column_name for p in profiles if p.data_type.startswith(TIME_TYPES)]
    present = {p.column_name for p in profiles if p.non_null_count}
    histograms = build_histograms(df, [n for n in numeric if n in present], weight)
    days = count_rows_per_day(df, [n for n in times if n in present], weight)
    return [
        replace(
            p,
            histogram=json.dumps(histograms[p.column_name])
            if p.column_name in histograms
            else None,
            rows_per_day=json.dumps(days[p.column_name]) if p.column_name in days else None,
        )
        for p in profiles
    ]


def bucket_of(col: Column, low: float, high: float) -> Column:
    width = (high - low) / BUCKETS
    return (
        sf.when(col.isNull(), sf.lit(-3))
        .when(col < low, sf.lit(-1))
        .when(col > high, sf.lit(-2))
        .when(sf.lit(width) == 0, sf.lit(0))
        .otherwise(sf.least(sf.floor((col - low) / width).cast("int"), sf.lit(BUCKETS - 1)))
    )


def count_cells(
    df: DataFrame, cells: list[Column], weight: str | None
) -> dict[tuple[int, Any], int]:
    stacked = df.select(sf.explode(sf.array(*cells)).alias("cell")).select("cell.*")
    grouped = stacked.where(sf.col("k").isNotNull()).groupBy("i", "k")
    rows = grouped.agg(count_of("w" if weight else None).alias("count")).collect()
    return {(int(r["i"]), r["k"]): int(r["count"]) for r in rows}


def build_histograms(
    df: DataFrame, names: list[str], weight: str | None = None
) -> dict[str, dict[str, Any]]:
    if not names:
        return {}
    values = [sf.col(f"`{n}`").cast("double") for n in names]
    framed = df.select(*[v.alias(f"v{i}") for i, v in enumerate(values)], *weight_column(weight))
    found_edges = framed.approxQuantile([f"v{i}" for i in range(len(names))], list(CLIP), 0.001)
    kept = [
        (i, n, e) for i, (n, e) in enumerate(zip(names, found_edges, strict=True)) if len(e) == 2
    ]
    if not kept:
        return {}
    w = sf.col(weight) if weight else sf.lit(1.0)
    cells = [
        sf.struct(sf.lit(i).alias("i"), bucket_of(sf.col(f"v{i}"), *e).alias("k"), w.alias("w"))
        for i, _, e in kept
    ]
    found = count_cells(framed, cells, weight)
    out = {}
    for i, name, (low, high) in kept:
        out[name] = {
            "low": low,
            "high": high,
            "counts": [found.get((i, n), 0) for n in range(BUCKETS)],
            "below": found.get((i, -1), 0),
            "above": found.get((i, -2), 0),
            "empty": found.get((i, -3), 0),
        }
    return out


def weight_column(weight: str | None) -> list[Column]:
    return [sf.col(weight)] if weight else []


def count_rows_per_day(
    df: DataFrame, names: list[str], weight: str | None = None
) -> dict[str, list[dict[str, Any]]]:
    if not names:
        return {}
    w = sf.col(weight) if weight else sf.lit(1.0)
    cells = [
        sf.struct(
            sf.lit(i).alias("i"),
            sf.to_date(sf.col(f"`{n}`")).cast("string").alias("k"),
            w.alias("w"),
        )
        for i, n in enumerate(names)
    ]
    found = count_cells(df, cells, weight)
    out: dict[str, list[dict[str, Any]]] = {n: [] for n in names}
    for (i, day), count in sorted(found.items(), key=lambda kv: (kv[0][0], str(kv[0][1]))):
        out[names[i]].append({"day": day, "count": count})
    return out


def add_chart_columns(spark: SparkSession, table: str) -> None:
    existing = {f.name for f in spark.table(table).schema.fields}
    for name in ("histogram", "rows_per_day", "estimate_note"):
        if name not in existing:
            spark.sql(f"ALTER TABLE {table} ADD COLUMN {name} string")


def write_profiles(
    spark: SparkSession,
    profiles: list[ColumnProfile],
    dataset_id: str,
    version: int,
    table: str,
) -> None:
    now = datetime.now(UTC).replace(tzinfo=None)
    rows = [
        (dataset_id, version, p.column_name, ordinal, p.data_type, p.row_count, p.null_count)
        + (p.non_null_count, p.distinct_count, p.min_value, p.max_value, p.mean)
        + ([{"value": v, "count": c} for v, c in p.top_values], now, p.histogram, p.rows_per_day)
        + (p.estimate_note,)
        for ordinal, p in enumerate(profiles, start=1)
    ]
    df = spark.createDataFrame(rows, PROFILE_SCHEMA)
    if not spark.catalog.tableExists(table):
        df.limit(0).writeTo(table).using("iceberg").partitionedBy(sf.col("dataset_id")).create()
    add_chart_columns(spark, table)
    spark.sql(
        f"DELETE FROM {table} WHERE dataset_id = '{dataset_id}' "
        f"AND dataset_version = {int(version)}"
    )
    df.writeTo(table).append()


def write_summary(s3: ObjectWriter, uri: str, rows: int, columns: int) -> None:
    bucket, _, key = uri.removeprefix("s3://").partition("/")
    body = json.dumps({"rowCount": rows, "columnCount": columns})
    s3.put_object(Bucket=bucket, Key=key, Body=body.encode(), ContentType="application/json")


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-profile")
    parser.add_argument("--dataset_id", type=check_dataset_id, required=True)
    parser.add_argument("--dataset_version", type=int, required=True)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    parser.add_argument("--summary_uri")
    args, _ = parser.parse_known_args(argv)
    return args


@dataclass(frozen=True)
class Metadata:
    rows: int
    bytes: int
    nulls: dict[str, int]


def read_metadata(
    spark: SparkSession, table: str, version: int, names: list[str]
) -> Metadata | None:
    files = spark.table(f"{table}.files")
    if "partition" not in files.columns:
        return None
    partition = files.schema["partition"].dataType
    if not isinstance(partition, st.StructType) or "_dataset_version" not in partition.names:
        return None
    mine = files.where(sf.col("partition._dataset_version") == version)
    metrics = files.schema["readable_metrics"].dataType
    tracked = [n for n in names if isinstance(metrics, st.StructType) and n in metrics.names]
    nulls = [sf.sum(f"readable_metrics.`{n}`.null_value_count").alias(n) for n in tracked]
    first = mine.agg(
        sf.sum("record_count").alias("_rows"), sf.sum("file_size_in_bytes").alias("_bytes"), *nulls
    ).first()
    if first is None or first["_rows"] is None:
        return Metadata(0, 0, {})
    found = {n: int(first[n]) for n in tracked if first[n] is not None}
    return Metadata(int(first["_rows"]), int(first["_bytes"]), found)


def is_exact(spark: SparkSession, table: str, meta: Metadata | None) -> bool:
    if meta is None or not spark.catalog.tableExists(table + SAMPLE_SUFFIX):
        return True
    return meta.rows <= EXACT_ROWS or meta.bytes <= EXACT_BYTES


def describe_sample(rows: int) -> str:
    error = 50 / max(rows, 1) ** 0.5
    return (
        f"Top values and charts are estimates from a {rows:,} row sample; "
        f"a share near 50% is within {error:.2f} points. Rows, nulls and distinct counts "
        "read every row."
    )


def apply_metadata(profiles: list[ColumnProfile], meta: Metadata, note: str) -> list[ColumnProfile]:
    out = []
    for p in profiles:
        nulls = meta.nulls.get(p.column_name, p.null_count)
        out.append(
            replace(
                p,
                row_count=meta.rows,
                null_count=nulls,
                non_null_count=meta.rows - nulls,
                estimate_note=note,
            )
        )
    return out


def profile_version(
    spark: SparkSession, source: str, version: int
) -> tuple[list[ColumnProfile], DataFrame]:
    df = spark.table(source).where(sf.col("_dataset_version") == version)
    names = [n for n in df.columns if not n.startswith("_")]
    meta = read_metadata(spark, source, version, names)
    sketched = read_sketches(spark, source)
    if meta is None or is_exact(spark, source, meta):
        return add_charts(df, profile_columns(df, distinct=sketched)), df
    sample = spark.table(source + SAMPLE_SUFFIX).where(sf.col("_dataset_version") == version)
    sample = sample.persist()
    note = describe_sample(int(sample.count()))
    profiles = apply_metadata(profile_columns(df, sample, WEIGHT, sketched), meta, note)
    return add_charts(sample, profiles, WEIGHT), df


def read_sketches(spark: SparkSession, source: str) -> dict[str, int] | None:
    if not spark.catalog.tableExists(source + SKETCH_SUFFIX):
        return None
    return distinct_from_sketches(spark, source)


def main(argv: list[str], s3: Any = None) -> tuple[int, int]:
    args = parse_args(argv)
    spark = build_session("ceap-profile", Catalog(args.catalog, args.catalog_id, args.warehouse))
    source = f"{args.catalog}.{NAMESPACE}.ds_{args.dataset_id}"
    profiles, df = profile_version(spark, source, args.dataset_version)
    table = f"{args.catalog}.{NAMESPACE}.profiles"
    write_profiles(spark, profiles, args.dataset_id, args.dataset_version, table)
    kinds.record(spark, df, source, profiles, args.dataset_version, argv, s3)
    rows = profiles[0].row_count if profiles else df.count()
    return rows, len(profiles)


def run(argv: list[str], s3: ObjectWriter) -> None:
    rows, columns = main(argv, s3)
    uri = parse_args(argv).summary_uri
    if uri:
        write_summary(s3, uri, rows, columns)
