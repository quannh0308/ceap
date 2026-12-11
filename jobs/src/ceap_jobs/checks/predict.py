from pyspark.sql import Column, DataFrame
from pyspark.sql import functions as sf

from ceap_jobs.checks.plan import Check, Roles, quote

SAMPLE_SHARE = 0.05
SAMPLE_CAP = 10_000
SEED = 7
ROW_ID = "_ceap_row"


def normalize(col: Column) -> Column:
    return sf.lower(sf.trim(sf.regexp_replace(col.cast("string"), r"\s+", " ")))


def can_predict(check: Check, roles: Roles) -> bool:
    keys = roles.entity_key
    return (
        check.kind == "not_empty"
        and len(keys) == 1
        and check.column not in keys
        and check.column not in roles.personal
    )


def measure_fillable(df: DataFrame, check: Check, roles: Roles) -> float | None:
    if not can_predict(check, roles) or check.condition is None:
        return None
    key = roles.entity_key[0]
    filled = (
        df.where(~check.condition & quote(key).isNotNull())
        .select(quote(key).cast("string").alias("k"), normalize(quote(check.column)).alias("v"))
        .withColumn(ROW_ID, sf.monotonically_increasing_id())
    )
    sample = filled.sample(fraction=SAMPLE_SHARE, seed=SEED).orderBy(ROW_ID).limit(SAMPLE_CAP)
    counts = filled.groupBy("k", "v").agg(sf.count(sf.lit(1)).alias("n"))
    return score_sample(sample, counts)


def score_sample(sample: DataFrame, counts: DataFrame) -> float | None:
    joined = sample.alias("s").join(counts.alias("c"), "k")
    left = sf.col("c.n") - sf.when(sf.col("c.v") == sf.col("s.v"), 1).otherwise(0)
    guesses = (
        joined.withColumn("left", left)
        .where(sf.col("left") > 0)
        .groupBy(sf.col(f"s.{ROW_ID}"), sf.col("s.v").alias("truth"))
        .agg(sf.max(sf.struct(sf.col("left"), sf.col("c.v").alias("guess"))).alias("best"))
    )
    right = guesses.where(sf.col("best.guess") == sf.col("truth")).count()
    total = sample.count()
    return right / total if total else None
