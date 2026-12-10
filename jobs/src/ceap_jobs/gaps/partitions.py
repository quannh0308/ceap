from datetime import date, timedelta

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf
from pyspark.sql.window import Window

SHORT_SHARE = 0.5
MEDIAN_DAYS = 7


def count_partitions(spark: SparkSession, table: str, first: date, last: date) -> DataFrame:
    days = spark.sql(
        f"SELECT explode(sequence(date '{first}', date '{last}', interval 1 day)) AS partition_day"
    )
    counts = spark.table(table).groupBy("partition_day").agg(sf.count(sf.lit(1)).alias("rows"))
    joined = days.join(counts, "partition_day", "left")
    return joined.select("partition_day", sf.coalesce("rows", sf.lit(0)).alias("rows"))


def trailing_median(counts: DataFrame, days: int = MEDIAN_DAYS) -> DataFrame:
    window = Window.orderBy("partition_day").rowsBetween(-days, -1)
    median = sf.percentile_approx("rows", 0.5, 10_000).over(window)
    return counts.withColumn("expected_rows", median.cast("long"))


def find_broken_partitions(
    spark: SparkSession, table: str, run_day: date, window_days: int = 14
) -> DataFrame:
    first = run_day - timedelta(days=window_days - 1)
    counts = count_partitions(spark, table, first - timedelta(days=MEDIAN_DAYS), run_day)
    rows = trailing_median(counts).where(sf.col("partition_day") >= sf.lit(first))
    reason = (
        sf.when(sf.col("rows") == 0, sf.lit("missing"))
        .when(sf.col("rows") < sf.col("expected_rows") * SHORT_SHARE, sf.lit("short"))
        .otherwise(sf.lit(None))
    )
    broken = rows.withColumn("reason", reason).where(sf.col("reason").isNotNull())
    return broken.select(
        sf.col("partition_day").cast("string").alias("subject"),
        sf.lit("partition").alias("field"),
        "reason",
        "rows",
        "expected_rows",
    ).orderBy("subject")
