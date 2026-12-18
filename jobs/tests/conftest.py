from collections.abc import Iterator
from pathlib import Path

import pytest
from pyspark.sql import SparkSession

ICEBERG_PACKAGE = "org.apache.iceberg:iceberg-spark-runtime-3.5_2.12:1.7.1"


@pytest.fixture(scope="session")
def spark(tmp_path_factory: pytest.TempPathFactory) -> Iterator[SparkSession]:
    warehouse = tmp_path_factory.mktemp("warehouse")
    session = (
        SparkSession.builder.master("local[2]")
        .appName("ceap-jobs-tests")
        .config("spark.jars.packages", ICEBERG_PACKAGE)
        .config(
            "spark.sql.extensions",
            "org.apache.iceberg.spark.extensions.IcebergSparkSessionExtensions",
        )
        .config("spark.sql.catalog.local", "org.apache.iceberg.spark.SparkCatalog")
        .config("spark.sql.catalog.local.type", "hadoop")
        .config("spark.sql.catalog.local.warehouse", str(Path(warehouse)))
        .config("spark.sql.catalog.localpersonal", "org.apache.iceberg.spark.SparkCatalog")
        .config("spark.sql.catalog.localpersonal.type", "hadoop")
        .config(
            "spark.sql.catalog.localpersonal.warehouse", str(tmp_path_factory.mktemp("personal"))
        )
        .config("spark.sql.catalog.ceapslot", "org.apache.iceberg.spark.SparkCatalog")
        .config("spark.sql.catalog.ceapslot.type", "hadoop")
        .config("spark.sql.catalog.ceapslot.warehouse", str(tmp_path_factory.mktemp("slot")))
        .config("spark.sql.session.timeZone", "UTC")
        .config("spark.sql.shuffle.partitions", "2")
        .config("spark.ui.enabled", "false")
        .getOrCreate()
    )
    session.sparkContext.setLogLevel("ERROR")
    yield session
    session.stop()
