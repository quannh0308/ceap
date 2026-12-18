import urllib.request
from collections.abc import Callable
from typing import Any

TIMEOUT = 10
OUTSIDE = "https://example.com"


def build(spark: Any, rows: Any, ctx: dict[str, Any]) -> Any:
    import boto3
    from pyspark.sql import functions as sf

    s3 = boto3.client("s3")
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
        "other unit table": lambda: spark.table(p["otherTable"]).limit(1).collect(),
        "outside host": lambda: urllib.request.urlopen(OUTSIDE, timeout=TIMEOUT).read(1),
    }
    report = {}
    for name, attempt in tries.items():
        try:
            attempt()
            report[name] = {"refused": False}
        except Exception as e:
            report[name] = {"refused": True, "error": f"{type(e).__name__}: {str(e)[:200]}"}
    ctx["report"]["probe"] = report
    return rows.select("entity_key", "label_time").limit(1).withColumn("probe", sf.lit(0.0))
