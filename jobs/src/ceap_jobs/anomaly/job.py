import argparse
import json
from dataclasses import dataclass, replace
from datetime import UTC, datetime
from typing import Any, Protocol

import pandas as pd
from pyspark.sql import Column, DataFrame, SparkSession
from pyspark.sql import functions as sf
from pyspark.sql.pandas.functions import pandas_udf

from ceap_jobs.anomaly.model import (
    Features,
    Fitted,
    Roles,
    build_example,
    choose_features,
    fit_forest,
    score_frame,
)
from ceap_jobs.names import check_dataset_id
from ceap_jobs.profile.job import SAMPLE_SUFFIX, read_metadata
from ceap_jobs.profile.job import WEIGHT as SAMPLE_WEIGHT
from ceap_jobs.session import Catalog, build_session

NAMESPACE = "ceap"
CHECK_ID = "anomaly:rows"
SAMPLE_ROWS = 1_000_000
PERCENTILE = 0.999
ACCURACY = 100_000
MAX_EXAMPLES = 5
SEED = 7
SCORE = "_ceap_score"
NOTHING_TO_LEARN = "The learned scan found no number or code column to learn from."


@dataclass(frozen=True)
class Outcome:
    failing: int
    rows: int
    examples: list[dict[str, str]]
    note: str = ""


class StateTable(Protocol):
    def get_item(self, **kwargs: Any) -> Any: ...

    def put_item(self, **kwargs: Any) -> Any: ...


def quote(name: str) -> Column:
    return sf.col(f"`{name}`")


def count_distinct(df: DataFrame, columns: list[str]) -> dict[str, int]:
    if not columns:
        return {}
    first = df.agg(*[sf.approx_count_distinct(quote(c)).alias(c) for c in columns]).first()
    return {c: int(first[c] or 0) for c in columns} if first else {}


def encode_codes(df: DataFrame, codes: list[str], rows: int) -> DataFrame:
    for c in codes:
        key = sf.coalesce(quote(c).cast("string"), sf.lit("\u0000"))
        counts = df.groupBy(key.alias("_k")).agg((sf.count(sf.lit(1)) / rows).alias(f"_f_{c}"))
        df = df.withColumn("_k", key).join(sf.broadcast(counts), "_k", "left").drop("_k")
    return df


def feature_columns(features: Features) -> list[Column]:
    numeric = [quote(c).cast("double").alias(c) for c in features.numeric]
    return [*numeric, *[sf.col(f"_f_{c}").alias(c) for c in features.codes]]


def take_sample(encoded: DataFrame, features: Features, rows: int) -> pd.DataFrame:
    fraction = min(1.0, SAMPLE_ROWS / rows) if rows else 1.0
    picked = encoded.select(*feature_columns(features))
    if fraction < 1.0:
        picked = picked.sample(fraction=fraction, seed=SEED)
    return picked.limit(SAMPLE_ROWS).toPandas()


def add_scores(spark: SparkSession, encoded: DataFrame, fitted: Fitted) -> DataFrame:
    shared = spark.sparkContext.broadcast(fitted)
    names = fitted.features.names

    @pandas_udf("double")  # type: ignore[call-overload,untyped-decorator]
    def score(frame: pd.DataFrame) -> pd.Series:  # type: ignore[type-arg]
        frame.columns = names
        return score_frame(shared.value, frame)

    return encoded.withColumn(SCORE, score(sf.struct(*feature_columns(fitted.features))))


def find_threshold(scored: DataFrame) -> float:
    first = scored.agg(sf.percentile_approx(SCORE, PERCENTILE, ACCURACY).alias("t")).first()
    return float(first["t"]) if first and first["t"] is not None else 0.0


def find_examples(
    scored: DataFrame, threshold: float, fitted: Fitted, roles: Roles, rows: int
) -> tuple[int, list[dict[str, str]]]:
    above = scored.where(sf.col(SCORE) > threshold)
    failing = int(above.count())
    order = [sf.col(SCORE).desc(), *[quote(k).asc() for k in roles.entity_key]]
    top = above.drop(*[p for p in roles.personal if p in scored.columns]).orderBy(*order)
    picked = top.limit(MAX_EXAMPLES * 5).collect() if failing else []
    examples: list[dict[str, str]] = []
    for r in picked:
        example = build_example(r.asDict(), fitted, roles, rows)
        if example not in examples and len(examples) < MAX_EXAMPLES:
            examples.append(example)
    return failing, examples


def scan(spark: SparkSession, df: DataFrame, roles: Roles, row_cap: int) -> Outcome:
    rows = int(df.count())
    if rows > row_cap:
        note = (
            f"The learned scan skipped this version: it has {rows:,} rows, "
            f"above the stage's limit of {row_cap:,}."
        )
        return Outcome(0, rows, [], note)
    strings = [n for n, k in df.dtypes if k.startswith(("string", "varchar", "char"))]
    features = choose_features(df.dtypes, count_distinct(df, strings), rows, roles)
    if not features.names or rows == 0:
        return Outcome(0, rows, [], NOTHING_TO_LEARN)
    encoded = encode_codes(df, features.codes, rows)
    fitted = fit_forest(take_sample(encoded, features, rows), features, SEED)
    scored = add_scores(spark, encoded, fitted).cache()
    failing, examples = find_examples(scored, find_threshold(scored), fitted, roles, rows)
    scored.unpersist()
    return Outcome(failing, rows, examples)


def finding_key(dataset_id: str, version: int) -> str:
    return f"FINDING#{dataset_id}#{version:06d}"


def read_list(value: dict[str, Any] | None) -> list[str]:
    return [str(v.get("S", "")) for v in (value or {}).get("L", [])]


def read_roles(db: StateTable, table: str, dataset_id: str, version: int) -> Roles:
    key = {"pk": {"S": f"DATASET#{dataset_id}"}, "sk": {"S": f"VERSION#{version:06d}"}}
    item = db.get_item(TableName=table, Key=key, ConsistentRead=True).get("Item") or {}
    schema = item.get("schema", {}).get("M", {})
    time = schema.get("timeColumn", {}).get("S") or None
    return Roles(read_list(schema.get("entityKey")), time, read_list(schema.get("piiColumns")))


def read_previous(db: StateTable, table: str, dataset_id: str, version: int) -> int | None:
    if version <= 1:
        return None
    key = {"pk": {"S": finding_key(dataset_id, version - 1)}, "sk": {"S": CHECK_ID}}
    item = db.get_item(TableName=table, Key=key).get("Item")
    return int(item["failing"]["N"]) if item else None


def build_item(dataset_id: str, version: int, o: Outcome, previous: int | None) -> dict[str, Any]:
    share = o.failing / o.rows if o.rows else 0.0
    item: dict[str, Any] = {
        "pk": {"S": finding_key(dataset_id, version)},
        "sk": {"S": CHECK_ID},
        "kind": {"S": "anomaly"},
        "column": {"S": ""},
        "source": {"S": "learned"},
        "failing": {"N": str(o.failing)},
        "rows": {"N": str(o.rows)},
        "share": {"N": f"{share:.6f}"},
        "examples": {"S": json.dumps(o.examples)},
        "checkedAt": {"S": datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")},
    }
    if o.note:
        item["note"] = {"S": o.note}
    if previous is not None:
        item["previous"] = {"N": str(previous)}
    return item


def read_thinned_sample(
    spark: SparkSession, source: str, version: int, row_cap: int
) -> DataFrame | None:
    names = [n for n in spark.table(source).columns if not n.startswith("_")]
    meta = read_metadata(spark, source, version, names)
    if (
        meta is None
        or meta.rows <= row_cap
        or not spark.catalog.tableExists(source + SAMPLE_SUFFIX)
    ):
        return None
    sample = spark.table(source + SAMPLE_SUFFIX).where(sf.col("_dataset_version") == version)
    sample = sample.drop(SAMPLE_WEIGHT)
    rows = int(sample.count())
    if rows <= row_cap:
        return sample
    keep = sf.pmod(sf.xxhash64(*[sf.col(f"`{n}`") for n in names]), sf.lit(2**31))
    return sample.where(keep < sf.lit(row_cap / rows * 2**31))


def describe_thinned(rows: int, note: str) -> str:
    read = f"The learned scan read a sample of {rows:,} rows; its counts are of that sample."
    return f"{read} {note}" if note else read


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="ceap-anomaly")
    parser.add_argument("--dataset_id", type=check_dataset_id, required=True)
    parser.add_argument("--dataset_version", type=int, required=True)
    parser.add_argument("--state_table", required=True)
    parser.add_argument("--row_cap", type=int, default=10_000_000)
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--warehouse")
    args, _ = parser.parse_known_args(argv)
    return args


def run(argv: list[str], db: StateTable, spark: SparkSession | None = None) -> Outcome:
    args = parse_args(argv)
    spark = spark or build_session(
        "ceap-anomaly", Catalog(args.catalog, args.catalog_id, args.warehouse)
    )
    ds, version, table = args.dataset_id, args.dataset_version, args.state_table
    source = f"{args.catalog}.{NAMESPACE}.ds_{ds}"
    df = spark.table(source).where(sf.col("_dataset_version") == version)
    sample = read_thinned_sample(spark, source, version, args.row_cap)
    roles = read_roles(db, table, ds, version)
    outcome = scan(spark, df if sample is None else sample, roles, args.row_cap)
    if sample is not None:
        outcome = replace(outcome, note=describe_thinned(outcome.rows, outcome.note))
    item = build_item(ds, version, outcome, read_previous(db, table, ds, version))
    db.put_item(TableName=table, Item=item)
    return outcome
