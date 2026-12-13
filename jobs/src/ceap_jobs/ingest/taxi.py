import argparse
from datetime import UTC, date, datetime
from typing import Any, Protocol

import boto3
from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.profile.job import add_charts, profile_columns, write_profiles
from ceap_jobs.session import Catalog, build_session

TAXI_DATASET = "taxi_trips"
TAXI_TABLE = f"ds_{TAXI_DATASET}"
TAXI_VERSION = 1
TAXI_KEY = "partition_day"
NAMESPACE = "ceap"


class StateTable(Protocol):
    def put_item(self, **kwargs: Any) -> Any: ...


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
        sf.to_date("pickup_datetime").alias("_ingest_day"),
        sf.lit(TAXI_VERSION).cast("int").alias("_dataset_version"),
    ).where(sf.col("partition_day") == sf.lit(partition_day))


def add_version_columns(spark: SparkSession, table: str) -> None:
    existing = {f.name for f in spark.table(table).schema.fields}
    for name, kind in (("_ingest_day", "date"), ("_dataset_version", "int")):
        if name not in existing:
            spark.sql(f"ALTER TABLE {table} ADD COLUMN {name} {kind}")


def load_taxi_partition(
    spark: SparkSession, landing_uri: str, partition_day: date, table: str
) -> int:
    df = read_taxi_day(spark, landing_uri, partition_day)
    if not spark.catalog.tableExists(table):
        df.limit(0).writeTo(table).using("iceberg").partitionedBy(sf.col("partition_day")).create()
    add_version_columns(spark, table)
    df.writeTo(table).overwritePartitions()
    return spark.table(table).where(sf.col("partition_day") == sf.lit(partition_day)).count()


def build_dataset_item(rows: int, columns: int, created: str, now: str) -> dict[str, Any]:
    version = f"VERSION#{TAXI_VERSION:06d}"
    schema = {
        "source": {"S": "user"},
        "entityKey": {"L": [{"S": TAXI_KEY}]},
        "timeColumn": {"S": TAXI_KEY},
        "meanings": {"M": {TAXI_KEY: {"S": "the day the trips were loaded for"}}},
        "rowNoun": {"S": "taxi trip"},
    }
    return {
        "pk": {"S": f"DATASET#{TAXI_DATASET}"},
        "sk": {"S": version},
        "gsi1pk": {"S": "CATALOG#DATASET"},
        "gsi1sk": {"S": f"{TAXI_DATASET}#{version}"},
        "status": {"S": "READY"},
        "format": {"S": "csv"},
        "fileName": {"S": "taxi_trips.csv"},
        "table": {"S": TAXI_TABLE},
        "rowCount": {"N": str(rows)},
        "columnCount": {"N": str(columns)},
        "createdAt": {"S": created},
        "updatedAt": {"S": now},
        "schemaStatus": {"S": "CONFIRMED"},
        "schema": {"M": schema},
        "confirmedBy": {"S": "ceap-taxi-load"},
        "confirmedAt": {"S": now},
    }


def register_taxi_dataset(
    spark: SparkSession, table: str, profiles_table: str, db: StateTable, state_table: str
) -> None:
    df = spark.table(table)
    profiles = add_charts(df, profile_columns(df))
    write_profiles(spark, profiles, TAXI_DATASET, TAXI_VERSION, profiles_table)
    rows = profiles[0].row_count if profiles else 0
    first = df.agg(sf.min(TAXI_KEY)).first()
    created = f"{first[0].isoformat()}T00:00:00Z" if first and first[0] else format_now()
    item = build_dataset_item(rows, len(profiles), created, format_now())
    db.put_item(TableName=state_table, Item=item)


def format_now() -> str:
    return datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-taxi-load")
    parser.add_argument("--partition_day", type=date.fromisoformat, required=True)
    parser.add_argument("--landing_uri", required=True)
    parser.add_argument("--ceap_action_id")
    parser.add_argument("--state_table")
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    args, _ = parser.parse_known_args(argv)
    return args


def main(argv: list[str]) -> int:
    args = parse_args(argv)
    spark = build_session("ceap-taxi-load", Catalog(args.catalog, args.catalog_id, args.warehouse))
    table = f"{args.catalog}.{NAMESPACE}.{TAXI_TABLE}"
    rows = load_taxi_partition(spark, args.landing_uri, args.partition_day, table)
    if args.state_table:
        profiles = f"{args.catalog}.{NAMESPACE}.profiles"
        register_taxi_dataset(spark, table, profiles, boto3.client("dynamodb"), args.state_table)
    return rows
