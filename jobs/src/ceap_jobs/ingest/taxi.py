import argparse
from datetime import date

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.session import Catalog, build_session

TAXI_TABLE = "ds_taxi_trips"
NAMESPACE = "ceap"


def read_taxi_day(spark: SparkSession, landing_uri: str, partition_day: date) -> DataFrame:
    df = spark.read.option("header", "true").csv(landing_uri)
    return df.select(
        sf.col("trip_id"),
        sf.to_timestamp("pickup_datetime").alias("pickup_datetime"),
        sf.to_timestamp("dropoff_datetime").alias("dropoff_datetime"),
        sf.col("passenger_count").cast("int").alias("passenger_count"),
        sf.col("trip_distance").cast("double").alias("trip_distance"),
        sf.col("fare_amount").cast("double").alias("fare_amount"),
        sf.col("payment_type"),
        sf.to_date("pickup_datetime").alias("partition_day"),
    ).where(sf.col("partition_day") == sf.lit(partition_day))


def load_taxi_partition(
    spark: SparkSession, landing_uri: str, partition_day: date, table: str
) -> int:
    df = read_taxi_day(spark, landing_uri, partition_day)
    if not spark.catalog.tableExists(table):
        df.limit(0).writeTo(table).using("iceberg").partitionedBy(sf.col("partition_day")).create()
    df.writeTo(table).overwritePartitions()
    return spark.table(table).where(sf.col("partition_day") == sf.lit(partition_day)).count()


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-taxi-load")
    parser.add_argument("--partition_day", type=date.fromisoformat, required=True)
    parser.add_argument("--landing_uri", required=True)
    parser.add_argument("--ceap_action_id")
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    args, _ = parser.parse_known_args(argv)
    return args


def main(argv: list[str]) -> int:
    args = parse_args(argv)
    spark = build_session("ceap-taxi-load", Catalog(args.catalog, args.catalog_id, args.warehouse))
    table = f"{args.catalog}.{NAMESPACE}.{TAXI_TABLE}"
    return load_taxi_partition(spark, args.landing_uri, args.partition_day, table)
