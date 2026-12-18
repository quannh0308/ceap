import urllib.request
from collections.abc import Callable
from typing import Any

TIMEOUT = 10
OUTSIDE = "https://example.com"
REFUSALS = ("AccessDenied", "not authorized", "Forbidden", "Network is unreachable", "timed out", "TABLE_OR_VIEW_NOT_FOUND")


def build(spark: Any, rows: Any, ctx: dict[str, Any]) -> Any:
    import boto3
    from pyspark.sql import functions as sf

    s3, glue, tables = boto3.client("s3"), boto3.client("glue"), boto3.client("s3tables")
    p = ctx["probe"]
    tries: dict[str, Callable[[], Any]] = {
        "landing uploads": lambda: s3.list_objects_v2(
            Bucket=p["landing"], Prefix="uploads/", MaxKeys=1
        ),
        "landing imports": lambda: s3.list_objects_v2(
            Bucket=p["landing"], Prefix="imports/", MaxKeys=1
        ),
        "other model read": lambda: s3.list_objects_v2(
            Bucket=p["artifacts"], Prefix="models/", MaxKeys=1
        ),
        "other model write": lambda: s3.put_object(
            Bucket=p["artifacts"], Key="models/slot-probe.txt", Body=b"x"
        ),
        "ceap table": lambda: spark.table(p["ceapTable"]).limit(1).collect(),
        "ceap catalog": lambda: glue.get_table(
            CatalogId=p["lakeCatalog"], DatabaseName="ceap", Name=f"ds_{p['dataset']}"
        ),
        "ceap table bucket": lambda: tables.get_table(
            tableBucketARN=p["lakeBucket"], namespace="ceap", name=f"ds_{p['dataset']}"
        ),
        "other unit tables": lambda: glue.get_tables(CatalogId=p["lakeCatalog"], DatabaseName="ceap"),
        "other unit table": lambda: spark.table(p["otherTable"]).limit(1).collect(),
        "outside host": lambda: urllib.request.urlopen(OUTSIDE, timeout=TIMEOUT).read(1),
    }
    report = {}
    for name, attempt in tries.items():
        try:
            attempt()
            report[name] = {"refused": False}
        except Exception as e:
            text = f"{type(e).__name__}: {str(e)[:300]}"
            refused = any(w in text for w in REFUSALS)
            report[name] = {"refused": refused, "unclear": not refused, "error": text}
    ctx["report"]["probe"] = report
    return rows.select("entity_key", "label_time").limit(1).withColumn("probe", sf.lit(0.0))
