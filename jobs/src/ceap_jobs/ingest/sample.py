from dataclasses import dataclass

from pyspark.sql import Column, DataFrame
from pyspark.sql import functions as sf

ROW_ID = "_row_id"
WEIGHT = "_sample_weight"
STRATUM = "_stratum"
MIN_SAMPLE = 1_000_000
MAX_SAMPLE = 20_000_000
STRATUM_FLOOR = 10_000
SCALE = 2**31
TIME_TYPES = ("timestamp", "date")
PARSED_SHARE = 0.99
PARTITION_BYTES = 256 * 1024 * 1024
MAX_PARTITIONS = 10_000
GRAINS = ("day", "month", "year")
EDGES = [0.001, 0.999]


def sample_size(rows: int) -> int:
    return min(rows, max(MIN_SAMPLE, min(rows // 100, MAX_SAMPLE)))


def identify_rows(df: DataFrame, dataset: str, version: int, identity: list[Column]) -> DataFrame:
    return df.withColumn(ROW_ID, sf.xxhash64(sf.lit(dataset), sf.lit(version), *identity))


def keep(fraction: Column) -> Column:
    return sf.pmod(sf.col(ROW_ID), sf.lit(SCALE)) < fraction * sf.lit(SCALE)


def take_uniform(df: DataFrame, rows: int) -> DataFrame:
    fraction = sample_size(rows) / rows if rows else 1.0
    return df.where(keep(sf.lit(fraction)))


def share_by_stratum(counts: dict[object, int], rows: int) -> dict[object, float]:
    want = sample_size(rows)
    out = {}
    for key, n in counts.items():
        target = max(min(n, STRATUM_FLOOR), want * n / rows if rows else n)
        out[key] = min(1.0, target / n) if n else 1.0
    return out


def take_stratified(df: DataFrame, stratum: Column, rows: int) -> DataFrame:
    spark = df.sparkSession
    keyed = df.withColumn(STRATUM, sf.coalesce(stratum.cast("string"), sf.lit("")))
    counts = {r[STRATUM]: int(r["count"]) for r in keyed.groupBy(STRATUM).count().collect()}
    shares = share_by_stratum(counts, rows)
    plan = spark.createDataFrame(
        [(k, counts[k], s) for k, s in shares.items()],
        f"{STRATUM} string, _n long, _share double",
    )
    picked = keyed.join(sf.broadcast(plan), STRATUM, "left").where(keep(sf.col("_share")))
    got = picked.groupBy(STRATUM).count().withColumnRenamed("count", "_k")
    weighted = picked.join(sf.broadcast(got), STRATUM, "left")
    return weighted.withColumn(WEIGHT, (sf.col("_n") / sf.col("_k")).cast("double")).drop(
        STRATUM, "_n", "_share", "_k"
    )


@dataclass(frozen=True)
class TimeRule:
    column: str | None
    grain: str | None
    reason: str


def find_time_column(sample: DataFrame) -> str | None:
    times = [n for n, k in sample.dtypes if k.startswith(TIME_TYPES) and not n.startswith("_")]
    if not times:
        return None
    first = sample.agg(sf.count(sf.lit(1)).alias("n"), *[sf.count(f"`{n}`") for n in times]).first()
    rows = int(first[0]) if first else 0
    for i, name in enumerate(times):
        if rows and first is not None and int(first[i + 1]) >= PARSED_SHARE * rows:
            return name
    return None


def truncate(col: Column, grain: str) -> Column:
    return sf.date_trunc(grain, col.cast("timestamp"))


def count_occupied(sample: DataFrame, column: str) -> dict[str, int]:
    micros = sf.unix_micros(sf.col(f"`{column}`").cast("timestamp"))
    edges = sample.select(micros.alias("t")).approxQuantile("t", EDGES, 0.0001)
    if len(edges) < 2:
        return {}
    low, high = edges
    inside = sample.where(micros.between(low, high))
    counts = [sf.count_distinct(truncate(sf.col(f"`{column}`"), g)).alias(g) for g in GRAINS]
    first = inside.agg(*counts).first()
    return {g: int(first[g]) for g in GRAINS} if first else {}


def pick_grain(occupied: dict[str, int], total_bytes: int) -> str | None:
    for grain in GRAINS:
        n = occupied.get(grain, 0)
        if 0 < n <= MAX_PARTITIONS and total_bytes / n >= PARTITION_BYTES:
            return grain
    return None


def choose_time_rule(sample: DataFrame, total_bytes: int) -> TimeRule:
    column = find_time_column(sample)
    if column is None:
        return TimeRule(None, None, "no time column parses for 99% of sample rows")
    occupied = count_occupied(sample, column)
    grain = pick_grain(occupied, total_bytes)
    if grain is None:
        return TimeRule(column, None, f"{total_bytes} bytes fill no {column} grain to 256 MB")
    reason = f"{occupied[grain]} occupied {grain}s of {total_bytes} bytes, at least 256 MB each"
    return TimeRule(column, grain, reason)
