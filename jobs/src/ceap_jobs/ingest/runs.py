from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.ingest.sample import MAX_SAMPLE, SCALE, WEIGHT

SKETCH_SUFFIX = "__sketch"
LG_K = 12


def thin_shares(
    sample_rows: dict[int, int], table_rows: dict[int, int], cap: int
) -> dict[int, float]:
    if sum(sample_rows.values()) <= cap:
        return {}
    total = sum(table_rows.values())
    out = {}
    for run, have in sorted(sample_rows.items()):
        target = cap * table_rows.get(run, 0) / total if total else 0
        if have > target:
            out[run] = target / have
    return out


def count_by_run(spark: SparkSession, table: str, version: int) -> dict[int, int]:
    rows = spark.table(table).where(sf.col("_dataset_version") == version).groupBy("_run").count()
    return {int(r["_run"]): int(r["count"]) for r in rows.collect()}


def thin_samples(
    spark: SparkSession, sample_table: str, version: int, cap: int = MAX_SAMPLE
) -> dict[int, float]:
    table = sample_table.removesuffix("__sample")
    shares = thin_shares(
        count_by_run(spark, sample_table, version), count_by_run(spark, table, version), cap
    )
    if not shares:
        return {}
    df = spark.table(sample_table)
    data = [sf.col(f"`{n}`") for n in df.columns if not n.startswith("_")]
    seed = sf.pmod(sf.xxhash64(sf.col("_run"), *data), sf.lit(SCALE))
    runs = list(shares)
    share = sf.coalesce(*[sf.when(sf.col("_run") == r, sf.lit(s)) for r, s in shares.items()])
    kept = (
        df.where((sf.col("_dataset_version") == version) & sf.col("_run").isin(runs))
        .where(seed < share * sf.lit(SCALE))
        .withColumn(WEIGHT, sf.col(WEIGHT) / share)
    )
    kept.writeTo(sample_table).overwritePartitions()
    return shares


def write_sketches(df: DataFrame, table: str, run: int) -> None:
    names = [n for n in df.columns if not n.startswith("_")]
    aggs = [sf.hll_sketch_agg(sf.col(f"`{n}`").cast("string"), LG_K).alias(n) for n in names]
    first = df.agg(*aggs).first()
    rows = [(run, n, bytes(first[n]) if first and first[n] is not None else None) for n in names]
    spark = df.sparkSession
    out = spark.createDataFrame(rows, "_run int, column_name string, sketch binary")
    target = table + SKETCH_SUFFIX
    if not spark.catalog.tableExists(target):
        out.limit(0).writeTo(target).using("iceberg").partitionedBy(sf.col("_run")).create()
    out.writeTo(target).overwritePartitions()


def distinct_from_sketches(spark: SparkSession, table: str) -> dict[str, int]:
    sketches = spark.table(table + SKETCH_SUFFIX).where(sf.col("sketch").isNotNull())
    merged = sketches.groupBy("column_name").agg(sf.hll_union_agg("sketch", True).alias("u"))
    rows = merged.select("column_name", sf.hll_sketch_estimate("u").alias("n")).collect()
    return {str(r["column_name"]): int(r["n"]) for r in rows}
