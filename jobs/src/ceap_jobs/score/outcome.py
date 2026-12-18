from typing import Any

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.brain.generic import NAMESPACE, Spec, apply_codes, feature_table, safe_name
from ceap_jobs.brain.outcome import Items, Loader, outcome_sk, put_blob, read_blob, score_rows
from ceap_jobs.monitor.outcome_drift import measure_drift
from ceap_jobs.trust.bins import BUDGET

WATCH_SHARE = 0.05


def score_table(catalog: str, spec: Spec) -> str:
    return f"{catalog}.{NAMESPACE}.ds_{spec['dataset']}__score_{safe_name(spec['name'])}"


def read_model(s3: Any, uri: str) -> bytes:
    bucket, key = uri.removeprefix("s3://").split("/", 1)
    body: bytes = s3.get_object(Bucket=bucket, Key=key)["Body"].read()
    return body


def band_rows(scored: DataFrame, version: str) -> tuple[DataFrame, float, float]:
    alert, watch = scored.approxQuantile("chance", [1 - BUDGET, 1 - WATCH_SHARE], 0.0001)
    band = (
        sf.when(sf.col("chance") >= alert, "high")
        .when(sf.col("chance") >= watch, "medium")
        .otherwise("low")
    )
    out = scored.select(
        "entity_key",
        "chance",
        band.alias("band"),
        (sf.col("chance") >= alert).alias("alert"),
        sf.lit(version).alias("model_version"),
    )
    return out, alert, watch


def score_outcome(
    spark: SparkSession,
    catalog: str,
    db: Items,
    table: str,
    spec: Spec,
    load: Loader,
    stamp: str,
    s3: Any = None,
    features: str = "",
) -> dict[str, Any]:
    """Scores every population row of the pinned version with the champion and writes the score
    table and its drift. A features-app champion reads the features its app built on this version.
    """
    import boto3

    pk = f"BRAIN#{spec['dataset']}"
    body = read_blob(db, table, pk, outcome_sk(spec))
    champion = body.get("champion")
    if not champion:
        return {"state": "skipped", "reason": "the outcome has no champion"}
    stage = champion.get("stage") or {}
    if stage.get("stage") == "features" and not features:
        return {
            "state": "skipped",
            "reason": f"the champion's features come from the app {stage.get('app')}, "
            "so its new versions score through the slot workflow",
        }
    names = champion["features"]
    raw = read_model(s3 or boto3.client("s3"), champion["modelUri"])
    feat = apply_codes(
        spark.table(features or feature_table(catalog, spec)).where("in_population"),
        champion.get("codes") or {},
    )
    scored = score_rows(
        feat.select("entity_key", *names), names, raw, champion["calibrator"], load
    ).cache()
    rows, alert, watch = band_rows(scored, champion["run"])
    target = score_table(catalog, spec)
    rows.writeTo(target).using("iceberg").partitionedBy(sf.col("model_version")).createOrReplace()
    counts = {r["band"]: int(r["count"]) for r in rows.groupBy("band").count().collect()}
    version = int(spec["label"]["version"])
    summary = {
        "table": target,
        "scored": sum(counts.values()),
        "alerts": counts.get("high", 0),
        "watch": counts.get("medium", 0),
        "alertCut": alert,
        "watchCut": watch,
        "dataVersion": version,
        "modelRun": champion["run"],
        "scoredAt": stamp,
    }
    summary["drift"] = measure_drift(db, table, spec, champion, scored, version, stamp)
    body["scores"] = summary
    put_blob(db, table, pk, outcome_sk(spec), body, stamp)
    return summary
