from functools import reduce

from pyspark.sql import Column, DataFrame
from pyspark.sql import functions as sf
from pyspark.sql.window import Window

from ceap_jobs.cube.plan import DERIVED, Plan, Rule

DAY_HOURS = tuple(range(7, 19))
NIGHT_HOURS = tuple(range(0, 6))
TENURE_BANDS = ((0, 0, "0"), (1, 12, "1-12"), (13, 24, "13-24"), (25, 48, "25-48"))


def c(name: str) -> Column:
    return sf.col(f"`{name}`")


def number(name: str) -> Column:
    return sf.col(name) if name.startswith("_") else c(name).cast("double")


def text(name: str) -> Column:
    return sf.coalesce(c(name).cast("string"), sf.lit("")) if name else sf.lit("")


def place_id(name: str) -> Column:
    """place_id writes a zone id read as a decimal, such as 161.0, as its whole number."""
    return sf.regexp_replace(text(name), r"^(-?[0-9]+)\.0+$", "$1")


def add_derived(df: DataFrame, plan: Plan) -> DataFrame:
    if plan.time and plan.end:
        start, end = c(plan.time).cast("timestamp"), c(plan.end).cast("timestamp")
        df = df.withColumn("_duration", (end.cast("long") - start.cast("long")).cast("double"))
        if plan.distance:
            speed = sf.when(
                sf.col("_duration") > 0, number(plan.distance) * 3600.0 / sf.col("_duration")
            )
            df = df.withColumn("_speed", speed)
    if plan.tenure == "_tenure" and plan.tenure_from:
        df = df.withColumn("_tenure", tenure_months(plan))
    if plan.amount and plan.distance:
        fpm = sf.when(number(plan.distance) >= 0.5, number(plan.amount) / number(plan.distance))
        df = df.withColumn("_fpm", fpm)
    for name in DERIVED:
        if name not in df.columns:
            df = df.withColumn(name, sf.lit(None).cast("double"))
    return df


def tenure_months(plan: Plan) -> Column:
    """tenure_months is the months from joining to leaving, or to the last date if not left."""
    start = c(plan.tenure_from).cast("date")
    stop = c(plan.tenure_to).cast("date") if plan.tenure_to else sf.lit(None).cast("date")
    last = sf.max(sf.greatest(start, stop)).over(Window.partitionBy())
    months = sf.floor(sf.months_between(sf.coalesce(stop, last), start))
    return sf.when(months >= 0, months).cast("double")


SOFT_KINDS = ("drop", "refund")


def compare(r: Rule) -> Column:
    col, value = number(r.column), sf.lit(r.value)
    if r.op == "<":
        return col < value
    if r.op == ">":
        return col > value
    return col <= value if r.op == "<=" else col >= value


def rule_hit(r: Rule) -> Column:
    hit = compare(r)
    if r.unless_column:
        code = c(r.unless_column).cast("string")
        coded = code.isin(*r.unless_values)
        hit = hit & coded if r.kind == "reversal" else hit & (code.isNull() | ~coded)
    return sf.coalesce(hit, sf.lit(False))


def add_rules(df: DataFrame, plan: Plan) -> DataFrame:
    for i, r in enumerate(plan.rules):
        readable = r.column in df.columns and (not r.unless_column or r.unless_column in df.columns)
        df = df.withColumn(f"_r{i}", rule_hit(r) if readable else sf.lit(False))
    flags = [sf.col(f"_r{i}") for i in range(len(plan.rules))]
    clean = ~reduce(lambda a, b: a | b, flags) if flags else sf.lit(True)
    hard = [f for f, r in zip(flags, plan.rules, strict=True) if r.kind not in SOFT_KINDS]
    impossible = reduce(lambda a, b: a | b, hard) if hard else sf.lit(False)
    df = df.withColumn("_impossible", impossible)
    outcome = text(plan.outcome) == sf.lit(plan.outcome_value) if plan.outcome else sf.lit(False)
    return df.withColumn("_clean", clean).withColumn("_outcome", outcome)


def amount_band(col: Column) -> Column:
    exp = sf.least(sf.greatest(sf.floor(sf.log10(sf.abs(col))), sf.lit(-2)), sf.lit(9))
    low = sf.pow(sf.lit(10.0), exp).cast("decimal(14,2)").cast("string")
    high = sf.pow(sf.lit(10.0), exp + 1).cast("decimal(14,2)").cast("string")
    label = sf.concat(low, sf.lit(" to "), high)
    signed = sf.when(col < 0, sf.concat(sf.lit("-"), label)).otherwise(label)
    return sf.when(col.isNull(), sf.lit("")).when(col == 0, sf.lit("0")).otherwise(signed)


def hour_band(hour: Column) -> Column:
    day = hour.isin(*DAY_HOURS)
    night = hour.isin(*NIGHT_HOURS)
    return sf.when(day, "day").when(night, "night").when(hour >= 0, "other").otherwise("")


def tenure_band(col: Column) -> Column:
    out = sf.when(col.isNull(), sf.lit(""))
    for lo, hi, label in TENURE_BANDS:
        out = out.when((col >= lo) & (col <= hi), sf.lit(label))
    return out.otherwise(sf.lit(f"{TENURE_BANDS[-1][1] + 1}+"))


def add_time(df: DataFrame, plan: Plan) -> DataFrame:
    if plan.time and plan.time_kind == "index":
        step = c(plan.time).cast("long")
        df = df.withColumn("_month", sf.lit("")).withColumn("_day_type", sf.lit(""))
        df = df.withColumn("_hour", sf.coalesce(step, sf.lit(-1)).cast("int"))
        return df.withColumn("_day", sf.coalesce(sf.floor(step / 24).cast("string"), sf.lit("")))
    if not plan.time:
        df = df.withColumn("_month", sf.lit("")).withColumn("_day", sf.lit(""))
        return df.withColumn("_hour", sf.lit(-1)).withColumn("_day_type", sf.lit(""))
    t = c(plan.time).cast("timestamp")
    if plan.time_kind == "day_number":
        t = sf.to_timestamp(c(plan.time).cast("bigint").cast("string"), "yyyyMMdd")
    dow = sf.dayofweek(t)
    day_type = sf.when(dow.isin(1, 7), "weekend").when(dow.isNotNull(), "weekday").otherwise("")
    df = df.withColumn("_month", sf.coalesce(sf.date_format(t, "yyyy-MM"), sf.lit("")))
    df = df.withColumn("_day", sf.coalesce(sf.date_format(t, "yyyy-MM-dd"), sf.lit("")))
    return df.withColumn("_hour", sf.coalesce(sf.hour(t), sf.lit(-1))).withColumn(
        "_day_type", day_type
    )


def shape_keys(plan: Plan) -> tuple[Column, Column, Column, Column]:
    """shape_keys is the place, kind, band and extra key of one row for its shape."""
    empty = sf.lit("")
    if plan.shape == "trip":
        return place_id(plan.place), empty, empty, hour_band(sf.col("_hour"))
    if plan.shape == "transaction":
        band = amount_band(number(plan.amount)) if plan.amount else empty
        return empty, text(plan.type), band, empty
    if plan.shape == "log":
        return empty, text(plan.level), text(plan.template), text(plan.source)
    if plan.shape == "measurement":
        return empty, text(plan.type), empty, empty
    tenure = tenure_band(number(plan.tenure)) if plan.tenure else empty
    return empty, empty, empty, tenure


def add_keys(df: DataFrame, plan: Plan) -> DataFrame:
    df = add_time(df, plan)
    place, kind, band, extra = shape_keys(plan)
    df = df.withColumn("_place", place).withColumn("_kind", kind).withColumn("_band", band)
    return df.withColumn("_extra", extra).withColumn("_part", text(plan.partition))


def prepare(df: DataFrame, plan: Plan) -> DataFrame:
    keep = [c(n) for n in plan.columns() if n in df.columns]
    return add_keys(add_rules(add_derived(df.select(*keep), plan), plan), plan)
