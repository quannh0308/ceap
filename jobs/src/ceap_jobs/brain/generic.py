import re
from typing import Any

from pyspark.sql import Column, DataFrame, SparkSession, Window
from pyspark.sql import functions as sf

from ceap_jobs.brain.goal import to_spark
from ceap_jobs.names import check_dataset_id

NAMESPACE = "ceap"
DAY = 86400
WINDOWS = (1, 7, 30, 90)
MAX_FEATURES = 200
MAX_CATEGORY_VALUES = 1000
COLUMN = re.compile(r"^[A-Za-z_][A-Za-z0-9_ ]{0,127}$")
ROLES = ("numbers", "categories", "amounts", "distinct")
Spec = dict[str, Any]


def check_spec(spec: Spec) -> Spec:
    check_dataset_id(spec["dataset"])
    label, entity = spec["label"], spec["entity"]
    check_dataset_id(label["table"])
    int(label["version"])
    if label.get("kind", "column") != "column":
        raise ValueError(f"outcome {spec['name']!r}: only column outcomes are built in 44c")
    to_spark(label["condition"])
    if spec.get("population"):
        to_spark(spec["population"])
    names = [*keys_of(spec), entity["time"], *(spec.get("history") or {}).values()]
    for role in ROLES:
        names += spec.get(role, [])
    for name in names:
        if not COLUMN.match(str(name)):
            raise ValueError(f"{name!r} in outcome {spec['name']!r} is not a column name")
    leaked = set(spec.get("leakage", [])) & {n for r in ROLES for n in spec.get(r, [])}
    if leaked:
        raise ValueError(f"leakage columns {sorted(leaked)} are listed as features")
    return spec


def keys_of(spec: Spec) -> list[str]:
    key = spec["entity"]["key"]
    return [key] if isinstance(key, str) else list(key)


def safe_name(name: str) -> str:
    return re.sub(r"[^a-z0-9_]", "_", name.lower())


def feature_table(catalog: str, spec: Spec) -> str:
    return f"{catalog}.{NAMESPACE}.ds_{spec['dataset']}__feat_{safe_name(spec['name'])}"


def quote(name: str) -> Column:
    return sf.col(f"`{name}`")


def read_rows(spark: SparkSession, catalog: str, spec: Spec) -> DataFrame:
    label = spec["label"]
    table = f"{catalog}.{NAMESPACE}.ds_{label['table']}"
    return spark.table(table).where(sf.col("_dataset_version") == sf.lit(int(label["version"])))


def epoch(df: DataFrame, column: str) -> Column:
    if is_clock(df, column):
        return sf.unix_timestamp(quote(column).cast("timestamp")).cast("double")
    return quote(column).cast("double")


def is_clock(df: DataFrame, column: str) -> bool:
    kind = dict(df.dtypes)[column]
    return kind.startswith("timestamp") or kind == "date"


def build_frames(key: str) -> dict[int, Any]:
    order = Window.partitionBy(quote(key)).orderBy("_t")
    return {d: order.rangeBetween(-d * DAY, -1) for d in WINDOWS}


def history_columns(spec: Spec) -> list[Column]:
    key = (spec.get("history") or {}).get("key")
    if not key:
        return []
    frames = build_frames(key)
    cols = []
    for d, frame in frames.items():
        cols.append(sf.count(sf.lit(1)).over(frame).cast("double").alias(f"h_n_{d}d"))
        for a in spec.get("amounts", []):
            for fn in ("sum", "avg", "max"):
                agg = getattr(sf, fn)(quote(a).cast("double")).over(frame)
                cols.append(agg.alias(f"h_{fn}_{safe_name(a)}_{d}d"))
        for c in spec.get("distinct", []):
            seen = sf.size(sf.array_distinct(sf.collect_list(quote(c)).over(frame)))
            cols.append(seen.cast("double").alias(f"h_distinct_{safe_name(c)}_{d}d"))
    prev = Window.partitionBy(quote(key)).orderBy("_t").rangeBetween(Window.unboundedPreceding, -1)
    cols.append(((sf.col("_t") - sf.max("_t").over(prev)) / DAY).alias("h_days_since_prev"))
    return cols


def row_columns(df: DataFrame, spec: Spec) -> list[Column]:
    cols = [quote(c).cast("double").alias(f"r_{safe_name(c)}") for c in spec.get("numbers", [])]
    if is_clock(df, spec["entity"]["time"]):
        t = quote(spec["entity"]["time"]).cast("timestamp")
        cols += [
            sf.hour(t).cast("double").alias("t_hour"),
            sf.dayofweek(t).cast("double").alias("t_weekday"),
        ]
    return cols


def label_column(spec: Spec) -> Column:
    hit = sf.expr(to_spark(spec["label"]["condition"]))
    return sf.when(hit, 1).otherwise(0).alias("label")


def population_column(spec: Spec) -> Column:
    pop = spec.get("population")
    return (sf.expr(to_spark(pop)) if pop else sf.lit(True)).alias("in_population")


def build_features(df: DataFrame, spec: Spec) -> DataFrame:
    """Builds every feature in one window pass over all rows of the version, before sampling."""
    entity = spec["entity"]
    base = df.withColumn("_t", epoch(df, entity["time"]))
    rule = [c for c in (spec.get("rule") or {}).get("columns", []) if c]
    extra = list(dict.fromkeys([*rule, *spec.get("categories", [])]))
    key = sf.concat_ws("|", *[quote(k).cast("string") for k in keys_of(spec)])
    keep = [key.alias("entity_key"), sf.col("_t").alias("label_time")]
    keep += [quote(c).cast("string").alias(f"k_{safe_name(c)}") for c in extra]
    return base.select(
        *keep,
        label_column(spec),
        population_column(spec),
        *row_columns(df, spec),
        *history_columns(spec),
    )


def list_features(df: DataFrame) -> list[str]:
    return [c for c in df.columns if c[:2] in ("r_", "c_", "t_", "h_")]


def fit_codes(train: DataFrame, spec: Spec) -> dict[str, dict[str, float]]:
    """Frequency codes of each category, measured on the train window only."""
    out: dict[str, dict[str, float]] = {}
    total = max(1, train.count())
    for c in spec.get("categories", []):
        k = f"k_{safe_name(c)}"
        rows = (
            train.groupBy(k).count().orderBy(sf.desc("count")).limit(MAX_CATEGORY_VALUES).collect()
        )
        out[c] = {str(r[k]): r["count"] / total for r in rows}
    return out


def apply_codes(df: DataFrame, codes: dict[str, dict[str, float]]) -> DataFrame:
    for c, shares in codes.items():
        pairs = [x for kv in shares.items() for x in (sf.lit(kv[0]), sf.lit(kv[1]))]
        lookup = sf.create_map(*pairs) if pairs else sf.create_map()
        code = sf.coalesce(lookup[sf.col(f"k_{safe_name(c)}")], sf.lit(0.0)).cast("double")
        df = df.withColumn(f"c_{safe_name(c)}", code)
    return df


def rank_features(sample: Any, names: list[str], cap: int = MAX_FEATURES) -> list[str]:
    import numpy as np

    if len(names) <= cap:
        return names
    variance = {n: float(np.nanvar(sample[n].to_numpy(dtype=float))) for n in names}
    return sorted(names, key=lambda n: -variance[n])[:cap]


def write_features(spark: SparkSession, catalog: str, spec: Spec) -> tuple[str, int]:
    df = build_features(read_rows(spark, catalog, spec), spec)
    table = feature_table(catalog, spec)
    df.writeTo(table).using("iceberg").createOrReplace()
    return table, spark.table(table).count()
