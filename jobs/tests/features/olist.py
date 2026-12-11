from datetime import timedelta
from pathlib import Path

from pyspark.sql import SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.features.job import FeatureProgram

ROOT = Path(__file__).parent.parent.parent.parent
FIXTURE = ROOT / "fixtures" / "olist_orders.csv"
FEATURES_FILE = ROOT / "apps" / "review-request" / "template" / "features.sql"
FEATURES_SQL = FEATURES_FILE.read_text(encoding="utf-8")
ASK_DELAY = timedelta(days=7)
PROGRAM = FeatureProgram(
    program="review-request",
    dataset="olist_fixture",
    features_sql=FEATURES_SQL.replace("{{subject}}", "order_id"),
    pii=frozenset({"customer_id"}),
    dataset_version=3,
    catalog="local",
    namespace="features_fixture",
)


def load_olist(spark: SparkSession, p: FeatureProgram = PROGRAM) -> None:
    raw = spark.read.option("header", True).csv(str(FIXTURE))
    orders = raw.select(
        "order_id",
        "customer_id",
        "order_status",
        sf.to_timestamp("order_purchase_timestamp").alias("order_purchase_timestamp"),
        sf.to_timestamp("order_delivered_customer_date").alias("order_delivered_customer_date"),
        sf.col("review_score").cast("bigint").alias("review_score"),
    )
    orders.writeTo(p.table(f"ds_{p.dataset}")).using("iceberg").createOrReplace()
    delivered = orders.where(sf.col("order_delivered_customer_date").isNotNull())
    asked = delivered.select(
        sf.concat(sf.lit("a-"), "order_id").alias("action_id"),
        sf.lit("run-1").alias("run_id"),
        sf.col("order_id").alias("gap_id"),
        sf.col("order_id").alias("subject"),
        sf.lit("review-request").alias("program"),
        sf.lit("treated").alias("arm"),
        sf.lit("executed").alias("status"),
        sf.lit(False).alias("dry_run"),
        (sf.col("order_delivered_customer_date") + sf.expr("INTERVAL 7 DAYS")).alias("executed_at"),
        sf.col("review_score").isNotNull().alias("success"),
    )
    asked.drop("success").writeTo(p.table("actions")).using("iceberg").createOrReplace()
    asked.select("run_id", "gap_id", "arm", "success", sf.lit(True).alias("final")).writeTo(
        p.table("outcomes")
    ).using("iceberg").createOrReplace()
