import argparse
import json
from dataclasses import dataclass
from datetime import UTC, datetime
from typing import Any, Protocol

from pyspark.sql import DataFrame, SparkSession, Window
from pyspark.sql import functions as sf
from pyspark.sql import types as st

from ceap_jobs.names import check_dataset_id
from ceap_jobs.session import Catalog, build_session

NAMESPACE = "ceap"
TOP_VALUES = 10
NUMERIC_TYPES = ("tinyint", "smallint", "int", "bigint", "float", "double", "decimal")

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
    ]
)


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


class ObjectWriter(Protocol):
    def put_object(self, **kwargs: Any) -> Any: ...


def profile_columns(df: DataFrame) -> list[ColumnProfile]:
    kinds = [(name, kind) for name, kind in df.dtypes if not name.startswith("_")]
    aggs = [sf.count(sf.lit(1)).alias("rows")]
    for n, (name, kind) in enumerate(kinds):
        col = sf.col(f"`{name}`")
        aggs += [
            sf.count(col).alias(f"nn{n}"),
            sf.approx_count_distinct(col, rsd=0.01).alias(f"d{n}"),
            sf.min(col).cast("string").alias(f"min{n}"),
            sf.max(col).cast("string").alias(f"max{n}"),
            (sf.avg(col) if kind.startswith(NUMERIC_TYPES) else sf.lit(None)).alias(f"mean{n}"),
        ]
    first = df.agg(*aggs).first()
    stats = first.asDict() if first else {}
    rows = int(stats.get("rows") or 0)
    top = find_top_values(df, [name for name, _ in kinds])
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


def find_top_values(df: DataFrame, names: list[str]) -> list[list[tuple[str, int]]]:
    if not names:
        return []
    cells = [
        sf.struct(sf.lit(n).alias("i"), sf.col(f"`{name}`").cast("string").alias("value"))
        for n, name in enumerate(names)
    ]
    stacked = df.select(sf.explode(sf.array(*cells)).alias("cell")).select("cell.*")
    counts = stacked.where(sf.col("value").isNotNull()).groupBy("i", "value").count()
    rank = Window.partitionBy("i").orderBy(sf.desc("count"), sf.asc("value"))
    ranked = counts.withColumn("rank", sf.row_number().over(rank)).where(
        sf.col("rank") <= TOP_VALUES
    )
    top: list[list[tuple[str, int]]] = [[] for _ in names]
    for row in ranked.orderBy("i", "rank").collect():
        top[int(row["i"])].append((str(row["value"]), int(row["count"])))
    return top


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
        + ([{"value": v, "count": c} for v, c in p.top_values], now)
        for ordinal, p in enumerate(profiles, start=1)
    ]
    df = spark.createDataFrame(rows, PROFILE_SCHEMA)
    if not spark.catalog.tableExists(table):
        df.limit(0).writeTo(table).using("iceberg").partitionedBy(sf.col("dataset_id")).create()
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


def main(argv: list[str]) -> tuple[int, int]:
    args = parse_args(argv)
    spark = build_session("ceap-profile", Catalog(args.catalog, args.catalog_id, args.warehouse))
    source = f"{args.catalog}.{NAMESPACE}.ds_{args.dataset_id}"
    df = spark.table(source).where(sf.col("_dataset_version") == args.dataset_version)
    profiles = profile_columns(df)
    table = f"{args.catalog}.{NAMESPACE}.profiles"
    write_profiles(spark, profiles, args.dataset_id, args.dataset_version, table)
    rows = profiles[0].row_count if profiles else df.count()
    return rows, len(profiles)


def run(argv: list[str], s3: ObjectWriter) -> None:
    rows, columns = main(argv)
    uri = parse_args(argv).summary_uri
    if uri:
        write_summary(s3, uri, rows, columns)
