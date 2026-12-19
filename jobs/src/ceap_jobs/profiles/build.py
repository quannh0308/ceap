"""Profile builders: one long row (entity_key, measure, value) per entity and measure.

A share that an entity never shows is not written; a reader fills it with 0. Every entity gets a
`rows` measure, so a finder can keep only entities with enough rows.
"""

from collections.abc import Callable
from datetime import datetime
from functools import reduce

from pyspark.sql import Column, DataFrame, Window
from pyspark.sql import functions as sf

from ceap_jobs.cube.frame import NIGHT_HOURS, c, number
from ceap_jobs.profiles.plan import ProfilePlan

TOP_CODES = 30
DURATION = "_duration"
DAY_SECONDS = 86400.0


def long(df: DataFrame, key: str, measure: str, value: Column) -> DataFrame:
    return df.select(
        sf.col(key).cast("string").alias("entity_key"),
        sf.lit(measure).alias("measure"),
        value.cast("double").alias("value"),
    )


def stack(parts: list[DataFrame]) -> DataFrame:
    out = reduce(lambda a, b: a.unionByName(b), parts)
    return out.where(sf.col("value").isNotNull() & ~sf.isnan("value"))


def label(col: Column) -> Column:
    return sf.lower(sf.regexp_replace(col.cast("string"), "[^A-Za-z0-9]+", "_"))


def shares(
    df: DataFrame, key: str, category: Column, prefix: str, within: Column | None = None
) -> DataFrame:
    """shares is each category's share of the entity's rows, as measures `<prefix>_<category>`.

    With `within`, a share is of the entity's rows that hold the same `within` value, so a zone's
    weekday hours sum to 1 and its weekend hours to 1.
    """
    part = within if within is not None else sf.lit("")
    by = (
        df.select(key, category.alias("_cat"), part.alias("_within"), "_n")
        .groupBy(key, "_within", "_cat")
        .agg(sf.sum("_n").alias("n"))
    )
    total = sf.sum("n").over(Window.partitionBy(key, "_within"))
    by = by.withColumn("_share", sf.col("n") / total)
    return by.select(
        sf.col(key).cast("string").alias("entity_key"),
        sf.concat(sf.lit(prefix + "_"), label(sf.col("_cat"))).alias("measure"),
        sf.col("_share").cast("double").alias("value"),
    )


def ratio(top: Column, bottom: Column, scale: float = 1.0) -> Column:
    return sf.when(bottom > 0, top / bottom * scale)


def zone_profiles(base: DataFrame, plan: ProfilePlan) -> DataFrame:
    """zone_profiles reads the trip cube's base grain: hourly ride shape, speed, fare and card."""
    cells = base.withColumn("_n", sf.col("rows")).where(sf.col("place") != "")
    timed = cells.where((sf.col("hour") >= 0) & sf.col("day_type").isin("weekday", "weekend"))
    hourly = shares(
        timed,
        "place",
        sf.format_string("%s_h%02d", sf.col("day_type"), sf.col("hour")),
        "rides",
        sf.col("day_type"),
    )
    dist = sf.coalesce(sf.col("sums")[plan.distance], sf.lit(0.0)) if plan.distance else sf.lit(0)
    fare = sf.coalesce(sf.col("sums")[plan.amount], sf.lit(0.0)) if plan.amount else sf.lit(0)
    totals = cells.groupBy("place").agg(
        sf.sum("rows").alias("rows"),
        sf.sum("card").alias("card"),
        sf.sum(dist).alias("dist"),
        sf.sum(fare).alias("fare"),
        sf.sum(sf.coalesce(sf.col("sums")[DURATION], sf.lit(0.0))).alias("dur"),
    )
    parts = [
        long(totals, "place", "rows", sf.col("rows")),
        long(totals, "place", "card_share", ratio(sf.col("card"), sf.col("rows"))),
        hourly,
    ]
    if plan.distance:
        parts.append(long(totals, "place", "speed_mph", ratio(sf.col("dist"), sf.col("dur"), 3600)))
    if plan.distance and plan.amount:
        parts.append(long(totals, "place", "fare_per_mile", ratio(sf.col("fare"), sf.col("dist"))))
    return stack(parts)


def template_profiles(base: DataFrame) -> DataFrame:
    """template_profiles reads the log cube's base grain: hourly shape and level mix."""
    cells = base.withColumn("_n", sf.col("rows")).where(sf.col("band") != "")
    totals = cells.groupBy("band").agg(sf.sum("rows").alias("rows"))
    hours = cells.where(sf.col("hour") >= 0)
    return stack(
        [
            long(totals, "band", "rows", sf.col("rows")),
            shares(hours, "band", sf.format_string("h%02d", sf.col("hour")), "lines"),
            shares(cells, "band", sf.col("kind"), "level"),
        ]
    )


def amount_exponent(col: Column) -> Column:
    exp = sf.least(sf.greatest(sf.floor(sf.log10(sf.abs(col))), sf.lit(-2)), sf.lit(9))
    band = sf.concat(sf.lit("e"), exp.cast("int").cast("string"))
    return (
        sf.when(col.isNull(), sf.lit(None))
        .when(col == 0, "zero")
        .when(col < 0, "neg")
        .otherwise(band)
    )


def top_codes(rows: DataFrame) -> list[str]:
    counts = rows.groupBy("_code").count().orderBy(sf.desc("count"), "_code").limit(TOP_CODES)
    return [str(r["_code"]) for r in counts.collect()]


def card_profiles(table: DataFrame, plan: ProfilePlan) -> DataFrame:
    """card_profiles reads the rows: code mix, amount bands, night share and a flag share."""
    rows = table.select(c(plan.key).alias("_key"), *[c(n) for n in plan.columns() if n != plan.key])
    rows = rows.where(sf.col("_key").isNotNull()).withColumn("_n", sf.lit(1))
    totals = rows.groupBy("_key").agg(sf.count(sf.lit(1)).alias("rows"))
    parts = [long(totals, "_key", "rows", sf.col("rows"))]
    if plan.code:
        rows = rows.withColumn("_code", c(plan.code).cast("string"))
        keep = top_codes(rows.where(sf.col("_code").isNotNull()))
        code = sf.when(sf.col("_code").isin(*keep), sf.col("_code")).otherwise("other")
        parts.append(shares(rows, "_key", code, "code"))
    if plan.amount:
        bands = rows.withColumn("_band", amount_exponent(number(plan.amount)))
        parts.append(
            shares(bands.where(sf.col("_band").isNotNull()), "_key", sf.col("_band"), "amount")
        )
    if plan.time:
        night = sf.hour(c(plan.time).cast("timestamp")).isin(*NIGHT_HOURS).cast("double")
        parts.append(
            rows.groupBy("_key")
            .agg(sf.avg(night).alias("v"))
            .transform(lambda d: long(d, "_key", "night_share", sf.col("v")))
        )
    if plan.flag and plan.flag_value:
        hit = (c(plan.flag).cast("string") == sf.lit(plan.flag_value)).cast("double")
        flags = rows.groupBy("_key").agg(sf.avg(sf.coalesce(hit, sf.lit(0.0))).alias("v"))
        parts.append(long(flags, "_key", f"{plan.flag_name}_share", sf.col("v")))
    return stack(parts)


TRUTHY = ("yes", "true", "1")


def service_count(plan: ProfilePlan) -> Column:
    hits = [sf.lower(sf.trim(c(s).cast("string"))).isin(*TRUTHY).cast("int") for s in plan.services]
    return reduce(lambda a, b: a + sf.coalesce(b, sf.lit(0)), hits, sf.lit(0))


Reader = Callable[[str], DataFrame]


def latest_time(df: DataFrame, column: str) -> datetime | None:
    row = df.agg(sf.max(c(column).cast("timestamp")).alias("t")).first()
    return row["t"] if row else None


def joined_counts(read: Reader, plan: ProfilePlan) -> tuple[list[DataFrame], list[datetime]]:
    """joined_counts counts each joined table's rows per key, in total or per week of its span."""
    parts, ends = [], []
    for j in plan.joins:
        other = read(j.dataset).where(c(j.key).isNotNull())
        counts = other.groupBy(c(j.key).alias("_key")).agg(sf.count(sf.lit(1)).alias("n"))
        weeks = sf.lit(1.0)
        if j.time:
            span = other.agg(
                sf.min(c(j.time).cast("timestamp")).alias("lo"),
                sf.max(c(j.time).cast("timestamp")).alias("hi"),
            ).first()
            if span and span["hi"] is not None:
                ends.append(span["hi"])
                if j.per == "week":
                    days = (span["hi"] - span["lo"]).total_seconds() / DAY_SECONDS
                    weeks = sf.lit(max(1.0, days / 7))
        parts.append(long(counts, "_key", j.measure, sf.col("n") / weeks))
    return parts, ends


def looked_up(rows: DataFrame, read: Reader, plan: ProfilePlan) -> list[DataFrame]:
    parts = []
    for x in plan.lookups:
        values = read(x.dataset).select(
            c(x.on).cast("string").alias("_on"), number(x.column).alias("v")
        )
        pairs = rows.select("_key", c(x.on).cast("string").alias("_on")).join(values, "_on")
        means = pairs.groupBy("_key").agg(sf.avg("v").alias("v"))
        parts.append(long(means, "_key", x.measure, sf.col("v")))
    return parts


def customer_profiles(table: DataFrame, plan: ProfilePlan, read: Reader) -> DataFrame:
    """customer_profiles reads one row or more per customer, with counts from joined tables."""
    rows = table.select(c(plan.key).alias("_key"), *[c(n) for n in plan.columns() if n != plan.key])
    rows = rows.where(sf.col("_key").isNotNull())
    aggs = [sf.count(sf.lit(1)).alias("rows")]
    aggs += [sf.avg(number(m)).alias(f"_m{i}") for i, m in enumerate(plan.measures)]
    if plan.services:
        aggs.append(sf.avg(service_count(plan)).alias("_services"))
    if plan.since:
        aggs.append(sf.min(c(plan.since).cast("timestamp")).alias("_since"))
    per = rows.groupBy("_key").agg(*aggs)
    parts = [long(per, "_key", "rows", sf.col("rows"))]
    parts += [long(per, "_key", m, sf.col(f"_m{i}")) for i, m in enumerate(plan.measures)]
    if plan.services:
        parts.append(long(per, "_key", "service_count", sf.col("_services")))
    joins, ends = joined_counts(read, plan)
    if plan.since:
        ends += [t for t in [latest_time(rows, plan.since)] if t is not None]
        end = sf.lit(max(ends)).cast("timestamp") if ends else sf.current_timestamp()
        days = (end.cast("long") - sf.col("_since").cast("long")) / DAY_SECONDS
        parts.append(long(per, "_key", "tenure_days", days))
    keys = per.select(sf.col("_key").cast("string").alias("entity_key"))
    joins = [j.join(keys, "entity_key", "left_semi") for j in joins]
    return stack([*parts, *joins, *looked_up(rows, read, plan)])
