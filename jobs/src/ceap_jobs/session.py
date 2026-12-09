from dataclasses import dataclass

from pyspark.sql import SparkSession

ICEBERG_EXTENSIONS = "org.apache.iceberg.spark.extensions.IcebergSparkSessionExtensions"


@dataclass(frozen=True)
class Catalog:
    name: str
    glue_id: str | None = None
    warehouse: str | None = None


def build_session(app: str, catalog: Catalog) -> SparkSession:
    builder = (
        SparkSession.builder.appName(app)
        .config("spark.sql.extensions", ICEBERG_EXTENSIONS)
        .config("spark.sql.session.timeZone", "UTC")
    )
    if catalog.glue_id:
        prefix = f"spark.sql.catalog.{catalog.name}"
        builder = (
            builder.config(prefix, "org.apache.iceberg.spark.SparkCatalog")
            .config(f"{prefix}.catalog-impl", "org.apache.iceberg.aws.glue.GlueCatalog")
            .config(f"{prefix}.glue.id", catalog.glue_id)
            .config(f"{prefix}.warehouse", catalog.warehouse or "")
        )
    return builder.getOrCreate()
