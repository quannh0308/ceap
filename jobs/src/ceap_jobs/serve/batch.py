"""The batch serve job of a SageMaker-trained version: the score block's Glue run when the live
model trained on SageMaker. It builds every population row with today's feature code and the
version's own frequency codes, scores it (trees here, a network on CPU Batch Transform), writes
the score table, and writes what the event lane needs to give the same row the same score: the
serving file, the units' last rows and the history keys' earlier rows."""

from __future__ import annotations

import argparse
import json
import math
import sys
import time
from collections.abc import Iterable, Iterator
from typing import Any

from ceap_jobs.blocks.run import BlockError, Context, Result

SPEC_VERSION = 1
STORED_BY_ENTITY = "entity"
WINDOWS = (1, 7, 30, 90)
DAY = 86400.0
HISTORY_ROWS = 1000
PARITY_ROWS = 200
ONLINE_TTL_DAYS = 35
WRITE_BATCH = 25
WRITE_TRIES = 8
TRANSFORM_INSTANCE = "ml.m5.xlarge"
TRANSFORM_POLL = 30
TRANSFORM_HOURS = 6
CPU_SERVING = {"SAGEMAKER_TS_RESPONSE_TIMEOUT": "1800", "SAGEMAKER_MODEL_SERVER_WORKERS": "1"}


def serve_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-serve")
    parser.add_argument("--serve_request", default="")
    args, _ = parser.parse_known_args(argv)
    return args


def safe(name: str) -> str:
    from ceap_jobs.brain.generic import safe_name

    return safe_name(name)


def serve_table(catalog: str, family: str, recipe_id: str) -> str:
    return f"{catalog}.ceap.ds_{family}__serve_{safe(recipe_id)}"


def model_prefix(recipe_id: str, version: int) -> str:
    return f"models/{recipe_id}/{version}/sagemaker"


def online_pk(recipe_id: str, version: int) -> str:
    return f"FEATURES#recipe:{recipe_id}@{version}"


def run_serve(ctx: Context) -> Result:
    key = serve_args(sys.argv).serve_request
    if not key:
        raise BlockError("the serve job got no serve request")
    req = ctx.read_json(key)
    manifest = ctx.read_json(req["manifest"])
    learner = str(req["learner"])
    if learner == "xgboost":
        return serve_trees(ctx, req, manifest)
    if learner == "finetune":
        return serve_network(ctx, req, manifest)
    raise BlockError(
        f"a SageMaker {learner} version is not served in batch yet; "
        "only xgboost and finetune versions are"
    )


# --- rows ------------------------------------------------------------------------------------


def label_kind(req: dict[str, Any]) -> str:
    compiled = req["compiled"]
    if compiled.get("brain"):
        return "column"
    if compiled.get("plan"):
        return "event"
    raise BlockError("the serve job takes a classify recipe with a column or event label")


def column_rows(ctx: Context, req: dict[str, Any]) -> tuple[Any, Any, dict[str, Any]]:
    """Every population row of a column label, built by today's feature code, and the source rows it
    came from."""
    from pyspark.sql import functions as sf

    from ceap_jobs.blocks.train import brain_spec
    from ceap_jobs.brain.generic import build_features, keys_of, read_rows

    spec = brain_spec(req["compiled"]["brain"])
    source = read_rows(ctx.spark, ctx.args.catalog, spec)
    keyed = source.withColumn(
        "__entity_key", sf.concat_ws("|", *[sf.col(f"`{k}`").cast("string") for k in keys_of(spec)])
    )
    rows = build_features(source, spec)
    return rows.where("in_population"), keyed, spec


def event_rows(ctx: Context, req: dict[str, Any]) -> tuple[Any, None, dict[str, Any]]:
    """Every order an event label scores, as the practice scores build them, with its person."""
    from pyspark.sql import functions as sf

    from ceap_jobs.blocks import event
    from ceap_jobs.brain.examples import FEATURES, build_base, build_scoring

    plan = event.plan_of(req["compiled"], str(req.get("origin") or ""))
    base, reviews = build_base(ctx.spark, ctx.args.catalog, plan)
    rows = build_scoring(base.where(sf.col("person").isNotNull()), reviews)
    rows = rows.select(
        "entity_key",
        "person",
        sf.col("ordered").alias("_ordered"),
        *(sf.col(f).alias(f"r_{f}") for f in FEATURES),
    )
    return rows, None, {"plan": plan}


# --- the serving file ------------------------------------------------------------------------


def column_type(source: Any, column: str) -> str:
    return str(dict(source.dtypes).get(column, "string"))


def build_spec(
    req: dict[str, Any], manifest: dict[str, Any], kind: str, spec: dict[str, Any], source: Any
) -> dict[str, Any]:
    names = list(manifest["features"])
    out: dict[str, Any] = {
        "version": SPEC_VERSION,
        "recipeId": req["recipeId"],
        "modelVersion": int(req["modelVersion"]),
        "learner": req["learner"],
        "backend": "sagemaker",
        "features": names,
        "calibrator": req.get("calibrator") or {},
        "online": online_pk(req["recipeId"], int(req["modelVersion"])),
        "dataVersion": int(req.get("dataVersion") or 0),
        "scoredAt": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    }
    if kind == "event":
        out["stored"] = names
        out["storedBy"] = STORED_BY_ENTITY
        order_key = str(((spec.get("plan") or {}).get("orders") or {}).get("key") or "")
        if order_key:
            out["entityColumns"] = [{"column": order_key, "type": "string"}]
        return out
    from ceap_jobs.brain.generic import keys_of

    out["entityColumns"] = [
        {"column": str(k), "type": column_type(source, str(k))} for k in keys_of(spec)
    ]
    numbers = {f"r_{safe(c)}": str(c) for c in spec.get("numbers") or []}
    cats = {
        f"c_{safe(c)}": {"column": str(c), "type": column_type(source, str(c))}
        for c in spec.get("categories") or []
    }
    out["numbers"] = {f: c for f, c in numbers.items() if f in names}
    out["categories"] = {f: c for f, c in cats.items() if f in names}
    out["codes"] = {
        c["column"]: manifest.get("codes", {}).get(c["column"], {})
        for c in out["categories"].values()
    }
    time_col = str((spec.get("entity") or {}).get("time") or "")
    if time_col:
        kind_of = column_type(source, time_col)
        out["time"] = {
            "column": time_col,
            "clock": kind_of.startswith("timestamp") or kind_of == "date",
        }
    hist = spec.get("history") or {}
    if hist.get("key"):
        out["history"] = {
            "key": str(hist["key"]),
            "amounts": [str(a) for a in spec.get("amounts") or []],
            "distinct": [str(c) for c in spec.get("distinct") or []],
            "windows": list(WINDOWS),
        }
    return out


# --- scoring ---------------------------------------------------------------------------------


def score_trees_frame(rows: Any, names: list[str], raw: bytes, calibrator: dict[str, Any]) -> Any:
    """Scores every row with the trees as the Go event scorer reads them; the file goes to the
    workers once."""
    import numpy as np
    import pandas as pd

    from ceap_jobs.serve import trees

    model = rows.sparkSession.sparkContext.broadcast(raw)
    keep = rows.columns
    fields = ", ".join(f"`{c}` {t}" for c, t in rows.dtypes)

    def predict(batches: Iterable[pd.DataFrame]) -> Iterator[pd.DataFrame]:
        e = trees.load(model.value)
        for pdf in batches:
            x = pdf[names].to_numpy(dtype=np.float64, na_value=np.nan)
            score = trees.predict(e, x)
            out = pdf[keep].copy()
            out["score"] = score
            out["chance"] = trees.interp(calibrator, score)
            yield out

    return rows.mapInPandas(predict, f"{fields}, score double, chance double")


def serve_trees(ctx: Context, req: dict[str, Any], manifest: dict[str, Any]) -> Result:
    from pyspark.sql import functions as sf

    from ceap_jobs.brain.generic import apply_codes
    from ceap_jobs.serve import trees

    kind = label_kind(req)
    if kind == "column":
        rows, source, spec = column_rows(ctx, req)
    else:
        rows, source, spec = event_rows(ctx, req)
    rows = apply_codes(rows, manifest.get("codes") or {}) if kind == "column" else rows
    names = list(manifest["features"])
    missing = [n for n in names if n not in rows.columns]
    if missing:
        raise BlockError(
            f"the serve rows lack {len(missing)} of the version's features: "
            + ", ".join(missing[:8])
        )
    raw = read_bytes(ctx, req["trees"])
    e = trees.load(raw)
    if sorted(e.features) != sorted(names):
        raise BlockError(
            f"version {req['modelVersion']}: the trees read {len(e.features)} features "
            f"and the export lists {len(names)} other ones"
        )
    calibrator = (
        json.loads(read_bytes(ctx, req["calibratorKey"]) or b"{}")
        if req.get("calibratorKey")
        else {}
    )
    req["calibrator"] = calibrator
    scored = score_trees_frame(rows, e.features, raw, calibrator).cache()
    n = scored.count()
    if n == 0:
        raise BlockError("the version scored no population row of this data")
    version = int(req["modelVersion"])
    table = serve_table(ctx.args.catalog, req["family"], req["recipeId"])
    write_scores(
        ctx, scored.select(sf.col("entity_key").cast("string"), "score", "chance"), table, version
    )
    serving = build_spec(
        req, manifest, kind, spec, source.drop("__entity_key") if source is not None else rows
    )
    prefix = model_prefix(req["recipeId"], version)
    serving["trees"] = f"{prefix}/trees.json"
    ctx.put(f"{prefix}/trees.json", raw)
    ctx.put(f"{prefix}/calibrator.json", json.dumps(calibrator).encode())
    stored = write_rows(ctx, scored, serving) if serving.get("stored") else 0
    histories = (
        write_history(ctx, source, serving) if kind == "column" and serving.get("history") else 0
    )
    parity = write_parity(ctx, scored, source, serving, kind, prefix)
    ctx.put(
        f"models/{req['recipeId']}/{version}/serving.json",
        json.dumps(serving, default=float).encode(),
    )
    words = (
        f"Scored {n:,} rows with SageMaker model version {version} and wrote what the event "
        f"lane reads: {stored:,} stored feature rows, {histories:,} history keys and {parity} rows "
        "to check batch against event."
    )
    data = {
        "scores": {"table": table.split(".")[-1], "snapshot": None},
        "rows": n,
        "storedRows": stored,
    }
    return Result(words, data, (n, n, 0), ctx.glue_cost())


def write_scores(ctx: Context, scored: Any, table: str, version: int) -> None:
    from pyspark.sql import functions as sf

    out = scored.withColumn("model_version", sf.lit(version).cast("int")).withColumn(
        "scored_at", sf.current_timestamp()
    )
    if ctx.spark.catalog.tableExists(table):
        out.writeTo(table).overwritePartitions()
    else:
        out.writeTo(table).using("iceberg").partitionedBy(sf.col("model_version")).create()


def read_bytes(ctx: Context, key: str) -> bytes:
    body: bytes = ctx.s3.get_object(Bucket=ctx.bucket, Key=key)["Body"].read()
    return body


# --- online items ----------------------------------------------------------------------------


def finite(v: Any) -> bool:
    return v is not None and isinstance(v, (int, float)) and math.isfinite(float(v))


def number_text(v: float) -> str:
    return repr(float(v))


def row_item(pk: str, entity: str, features: dict[str, Any], ttl: int) -> dict[str, Any]:
    return {
        "pk": {"S": pk},
        "sk": {"S": f"ROW#{entity}"},
        "features": {"M": {k: {"N": number_text(v)} for k, v in features.items() if finite(v)}},
        "ttl": {"N": str(ttl)},
    }


def history_item(pk: str, key: str, body: dict[str, Any], ttl: int) -> dict[str, Any]:
    return {
        "pk": {"S": pk},
        "sk": {"S": f"HIST#{key}"},
        "rows": {"S": json.dumps(body, separators=(",", ":"))},
        "ttl": {"N": str(ttl)},
    }


def put_all(table: str, items: Iterable[dict[str, Any]]) -> int:
    """Writes items in batches of 25, sending back what DynamoDB left unprocessed, with backoff."""
    import boto3

    db = boto3.client("dynamodb")
    n = 0
    batch: list[dict[str, Any]] = []
    for item in items:
        batch.append(item)
        if len(batch) == WRITE_BATCH:
            n += send(db, table, batch)
            batch = []
    if batch:
        n += send(db, table, batch)
    return n


def send(db: Any, table: str, items: list[dict[str, Any]]) -> int:
    unsent: Any = {table: [{"PutRequest": {"Item": i}} for i in items]}
    for attempt in range(WRITE_TRIES):
        unsent = db.batch_write_item(RequestItems=unsent).get("UnprocessedItems") or {}
        if not unsent:
            return len(items)
        time.sleep(min(2**attempt * 0.1, 5))
    raise RuntimeError(
        f"DynamoDB left {len(unsent.get(table, []))} online items unwritten "
        f"after {WRITE_TRIES} tries"
    )


def ttl_now() -> int:
    return int(time.time()) + ONLINE_TTL_DAYS * 86400


def write_rows(ctx: Context, scored: Any, serving: dict[str, Any]) -> int:
    """The stored features of every scored row, keyed by its entity key. A unit (a customer) can own
    many scored rows (orders) with different features, so only the row itself gives an event the
    score batch gave it."""
    names, pk, table, ttl = serving["features"], serving["online"], ctx.args.state_table, ttl_now()
    rows = scored.select("entity_key", *names).dropDuplicates(["entity_key"])

    def write(part: Iterable[Any]) -> Iterator[int]:
        yield put_all(
            table,
            (row_item(pk, str(r["entity_key"]), {n: r[n] for n in names}, ttl) for r in part),
        )

    return int(sum(rows.rdd.mapPartitions(write).collect()))


def history_rows(spark_rows: Any, serving: dict[str, Any]) -> Any:
    """Each history key's rows within the longest window of its newest row, oldest first, and the
    newest time before them, as recipefeatures.HistoryItem reads them."""
    from pyspark.sql import Window
    from pyspark.sql import functions as sf

    from ceap_jobs.brain.generic import epoch

    h, time_col = serving["history"], serving["time"]["column"]
    df = spark_rows.withColumn("_t", epoch(spark_rows, time_col)).withColumn(
        "_k", sf.col(f"`{h['key']}`").cast("string")
    )
    df = df.where(sf.col("_k").isNotNull() & sf.col("_t").isNotNull())
    newest = sf.max("_t").over(Window.partitionBy("_k"))
    df = df.withColumn("_newest", newest).withColumn(
        "_recent", sf.col("_t") >= sf.col("_newest") - max(WINDOWS) * DAY
    )
    amounts = [
        sf.struct(sf.lit(a).alias("n"), sf.col(f"`{a}`").cast("double").alias("v"))
        for a in h["amounts"]
    ]
    distinct = [
        sf.struct(sf.lit(c).alias("n"), sf.col(f"`{c}`").cast("string").alias("v"))
        for c in h["distinct"]
    ]
    row = sf.struct(
        sf.col("_t").alias("t"),
        sf.array(*amounts).alias("a") if amounts else sf.lit(None).alias("a"),
        sf.array(*distinct).alias("d") if distinct else sf.lit(None).alias("d"),
    )
    recent = (
        df.where("_recent").groupBy("_k").agg(sf.sort_array(sf.collect_list(row)).alias("rows"))
    )
    before = df.where(~sf.col("_recent")).groupBy("_k").agg(sf.max("_t").alias("before"))
    return recent.join(before, "_k", "left")


def history_body(r: Any) -> dict[str, Any]:
    rows = []
    for x in r["rows"]:
        one: dict[str, Any] = {"t": float(x["t"])}
        a = {p["n"]: float(p["v"]) for p in (x["a"] or []) if finite(p["v"])}
        d = {p["n"]: p["v"] for p in (x["d"] or []) if p["v"] is not None}
        if a:
            one["a"] = a
        if d:
            one["d"] = d
        rows.append(one)
    body: dict[str, Any] = {"rows": rows[-HISTORY_ROWS:]}
    if len(rows) > HISTORY_ROWS:
        body["cut"] = True
        body["before"] = rows[-HISTORY_ROWS - 1]["t"]
    elif r["before"] is not None:
        body["before"] = float(r["before"])
    return body


def write_history(ctx: Context, source: Any, serving: dict[str, Any]) -> int:
    pk, table, ttl = serving["online"], ctx.args.state_table, ttl_now()
    grouped = history_rows(source, serving)

    def write(rows: Iterable[Any]) -> Iterator[int]:
        yield put_all(table, (history_item(pk, str(r["_k"]), history_body(r), ttl) for r in rows))

    return int(sum(grouped.rdd.mapPartitions(write).collect()))


# --- the batch against event check rows ------------------------------------------------------


def json_value(v: Any) -> Any:
    import datetime as dt

    if isinstance(v, dt.datetime):
        return v.strftime("%Y-%m-%d %H:%M:%S")
    if isinstance(v, dt.date):
        return v.isoformat()
    if isinstance(v, float) and not math.isfinite(v):
        return None
    if hasattr(v, "__float__") and not isinstance(v, (int, float, bool)):
        return float(v)
    return v


def write_parity(
    ctx: Context, scored: Any, source: Any, serving: dict[str, Any], kind: str, prefix: str
) -> int:
    """Up to 200 scored rows with the record an event would carry, so a check can send them through
    the lane. With history, each is its key's newest row, whose history the online item holds
    whole."""
    from pyspark.sql import Window
    from pyspark.sql import functions as sf

    picked = scored.select(
        "entity_key", "score", "chance", *(["label_time"] if kind == "column" else ["person"])
    )
    picked = picked.dropDuplicates(["entity_key"])
    if kind == "column" and serving.get("history"):
        hist = serving["history"]["key"]
        keyed = source.select(
            sf.col("__entity_key").alias("entity_key"),
            sf.col(f"`{hist}`").cast("string").alias("_hk"),
        )
        picked = picked.join(keyed, "entity_key")
        order = Window.partitionBy("_hk").orderBy(
            sf.col("label_time").desc(), sf.col("entity_key").desc()
        )
        picked = (
            picked.withColumn("_n", sf.row_number().over(order)).where("_n = 1").drop("_n", "_hk")
        )
    unit = "person" if kind == "event" else "entity_key"
    picked = (
        picked.withColumn("_h", sf.sha2(sf.col("entity_key").cast("string"), 256))
        .orderBy("_h")
        .limit(PARITY_ROWS)
    )
    lines = []
    if kind == "column":
        joined = picked.join(source.withColumnRenamed("__entity_key", "entity_key"), "entity_key")
        cols = [c for c in source.columns if c != "__entity_key" and not c.startswith("_")]
        for r in joined.collect():
            record = {c: json_value(r[c]) for c in cols} | {"entityKey": r["entity_key"]}
            lines.append(
                {
                    "entityKey": r["entity_key"],
                    "unitKey": str(r["entity_key"]),
                    "record": record,
                    "score": r["score"],
                    "chance": r["chance"],
                }
            )
    else:
        for r in picked.collect():
            lines.append(
                {
                    "entityKey": r["entity_key"],
                    "unitKey": str(r[unit]),
                    "record": {"entityKey": str(r["entity_key"])},
                    "score": r["score"],
                    "chance": r["chance"],
                }
            )
    body = "\n".join(json.dumps(x, default=float) for x in lines) + "\n"
    ctx.put(f"{prefix}/parity.jsonl", body.encode())
    return len(lines)


# --- networks --------------------------------------------------------------------------------


def text_columns(manifest: dict[str, Any]) -> list[str]:
    cols = [str(m["column"]) for m in manifest.get("media") or [] if m.get("inputKind") == "text"]
    if not cols:
        raise BlockError(
            "the version's export has no text column, so its network has nothing to read"
        )
    return cols


def network_rows(
    ctx: Context, req: dict[str, Any], manifest: dict[str, Any]
) -> tuple[Any, list[str]]:
    """Every population row with the text columns the network reads, joined from the source table as
    the export did."""
    from ceap_jobs.deep.export import join_media, label_source

    kind = label_kind(req)
    if kind != "column":
        raise BlockError(
            "a network version is served in batch for a column label; "
            "this recipe has an event label"
        )
    rows, _, _ = column_rows(ctx, req)
    source = label_source(kind, req["compiled"], str(req.get("origin") or ""), ctx.args.catalog)
    cols = text_columns(manifest)
    media = [{"column": c, "inputKind": "text"} for c in cols]
    return join_media(ctx.spark, rows.select("entity_key", "label_time"), source, media), cols


TEXT_SEP = "\n"


def join_text(row: Any, cols: list[str]) -> str:
    """The one text the network reads, as deep/infer.py joins a record's columns: a null as "". The
    serving copy keeps the archive's manifest out of the model server's way, so the model reads
    one "text" field."""
    return TEXT_SEP.join("" if row[c] is None else str(row[c]) for c in cols)


def model_data(uri: str) -> dict[str, Any]:
    """A serving copy laid out under a prefix is read uncompressed; an archive is read as it is."""
    if uri.endswith("/"):
        source = {"S3Uri": uri, "S3DataType": "S3Prefix", "CompressionType": "None"}
        return {"ModelDataSource": {"S3DataSource": source}}
    return {"ModelDataUrl": uri}


def transform_name(stage: str, recipe_id: str, version: int, run_id: str) -> str:
    import hashlib

    tail = hashlib.sha256(f"{recipe_id}|{version}|{run_id}".encode()).hexdigest()[:10]
    head = f"ceap-{stage}-{recipe_id}"[: 63 - len(tail) - 6].rstrip("-")
    return f"{head}-v{version}-{tail}"


def serve_network(ctx: Context, req: dict[str, Any], manifest: dict[str, Any]) -> Result:
    import boto3

    rows, cols = network_rows(ctx, req, manifest)
    version, family = int(req["modelVersion"]), str(req["family"])
    base = f"sagemaker/{family}/serve/{ctx.flow['runId']}"
    picked = rows.select("entity_key", *cols).collect()
    if not picked:
        raise BlockError("the version has no population row to score")
    lines = [
        json.dumps({"row_id": str(r["entity_key"]), "text": join_text(r, cols)}) for r in picked
    ]
    ctx.put(f"{base}/in/rows.jsonl", ("\n".join(lines) + "\n").encode())
    sm = boto3.client("sagemaker")
    name = transform_name(str(req["stage"]), str(req["recipeId"]), version, str(ctx.flow["runId"]))
    started = time.time()
    create_network_model(sm, name, req)
    try:
        done = run_transform(sm, name, ctx.bucket, base)
    finally:
        sm.delete_model(ModelName=name)
    if done["TransformJobStatus"] != "Completed":
        raise BlockError(
            f"the Batch Transform job {name} did not complete; the job's logs have the reason",
            f"{done['TransformJobStatus']}: {done.get('FailureReason', '')}",
        )
    out = read_bytes(ctx, f"{base}/out/rows.jsonl.out").decode()
    got = [json.loads(x) for x in out.splitlines() if x.strip()]
    hours = (time.time() - started) / 3600
    texts = {str(r["entity_key"]): {c: r[c] for c in cols} for r in picked}
    return write_network_scores(ctx, req, got, texts, version, len(picked), hours)


def create_network_model(sm: Any, name: str, req: dict[str, Any]) -> None:
    sm.create_model(
        ModelName=name,
        ExecutionRoleArn=req["role"],
        PrimaryContainer={
            "Image": req["cpuImage"],
            **model_data(str(req["modelData"])),
            "Environment": {
                "SAGEMAKER_PROGRAM": "inference.py",
                "SAGEMAKER_SUBMIT_DIRECTORY": "/opt/ml/model/code",
                "SAGEMAKER_MODEL_SERVER_TIMEOUT": "600",
                **CPU_SERVING,
            },
        },
        VpcConfig={"Subnets": req["subnets"], "SecurityGroupIds": req["groups"]},
        EnableNetworkIsolation=True,
        Tags=[
            {"Key": "ceap:recipe", "Value": str(req["recipeId"])},
            {"Key": "ceap:model-version", "Value": str(req["modelVersion"])},
        ],
    )


def run_transform(sm: Any, name: str, bucket: str, base: str) -> dict[str, Any]:
    sm.create_transform_job(
        TransformJobName=name,
        ModelName=name,
        MaxConcurrentTransforms=1,
        MaxPayloadInMB=1,
        BatchStrategy="MultiRecord",
        ModelClientConfig={"InvocationsTimeoutInSeconds": 1800, "InvocationsMaxRetries": 1},
        TransformInput={
            "DataSource": {
                "S3DataSource": {"S3DataType": "S3Prefix", "S3Uri": f"s3://{bucket}/{base}/in/"}
            },
            "ContentType": "application/jsonlines",
            "SplitType": "Line",
        },
        TransformOutput={
            "S3OutputPath": f"s3://{bucket}/{base}/out/",
            "Accept": "application/jsonlines",
            "AssembleWith": "Line",
        },
        TransformResources={"InstanceType": TRANSFORM_INSTANCE, "InstanceCount": 1},
        Tags=[{"Key": "ceap:serve", "Value": "batch"}],
    )
    deadline = time.time() + TRANSFORM_HOURS * 3600
    while True:
        d: dict[str, Any] = sm.describe_transform_job(TransformJobName=name)
        if d["TransformJobStatus"] in ("Completed", "Failed", "Stopped"):
            return d
        if time.time() > deadline:
            sm.stop_transform_job(TransformJobName=name)
            raise BlockError(
                f"Batch Transform {name} ran past {TRANSFORM_HOURS} hours and was stopped"
            )
        time.sleep(TRANSFORM_POLL)


def write_network_scores(
    ctx: Context,
    req: dict[str, Any],
    got: list[dict[str, Any]],
    texts: dict[str, dict[str, Any]],
    version: int,
    sent: int,
    hours: float,
) -> Result:
    cols = list(next(iter(texts.values()), {}))
    bad = [g for g in got if not finite(g.get("score"))]
    if len(got) != sent or bad:
        raise BlockError(
            f"Batch Transform returned {len(got):,} rows for {sent:,} sent, "
            f"{len(bad):,} without a finite score"
        )
    frame = ctx.spark.createDataFrame(
        [(str(g["row_id"]), float(g["score"]), float(g.get("chance", g["score"]))) for g in got],
        "entity_key string, score double, chance double",
    )
    table = serve_table(ctx.args.catalog, req["family"], req["recipeId"])
    write_scores(ctx, frame, table, version)
    prefix = model_prefix(req["recipeId"], version)
    serving = {
        "version": SPEC_VERSION,
        "recipeId": req["recipeId"],
        "modelVersion": version,
        "learner": req["learner"],
        "backend": "sagemaker",
        "features": [],
        "text": cols,
        "calibrator": {},
        "online": online_pk(req["recipeId"], version),
        "endpoint": req.get("endpoint") or "",
        "dataVersion": int(req.get("dataVersion") or 0),
        "scoredAt": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    }
    ctx.put(f"models/{req['recipeId']}/{version}/serving.json", json.dumps(serving).encode())
    lines = [
        {
            "entityKey": g["row_id"],
            "unitKey": str(g["row_id"]),
            "record": texts.get(str(g["row_id"]), {}),
            "score": g["score"],
            "chance": g.get("chance", g["score"]),
        }
        for g in sorted(got, key=lambda g: str(g["row_id"]))[:PARITY_ROWS]
    ]
    ctx.put(f"{prefix}/parity.jsonl", ("\n".join(json.dumps(x) for x in lines) + "\n").encode())
    usd = round(hours * float(req.get("transformUsdHour") or 0.23), 4)
    words = (
        f"Scored {len(got):,} rows with SageMaker model version {version} "
        f"on CPU Batch Transform ({hours * 60:.0f} minutes)."
    )
    data = {
        "scores": {"table": table.split(".")[-1], "snapshot": None},
        "rows": len(got),
        "units": len(got),
    }
    return Result(words, data, (sent, len(got), 0), ctx.glue_cost() + usd)
