from functools import reduce

from pyspark.sql import Column, DataFrame
from pyspark.sql import functions as sf
from pyspark.sql import types as st

from ceap_jobs.cube.digest import GRID, WEIGHTS
from ceap_jobs.cube.frame import number, text
from ceap_jobs.cube.plan import Plan

ACCURACY = 1000
KEYS = ("_month", "_day", "_hour", "_day_type", "_place", "_kind", "_band", "_extra")
COUNTS = ("rows", "clean_rows", "impossible", "outcome", "card", "cash")
SUMMED = ("s", "n", "p", "e", "r", "o", "z")
BASE_KEYS = {
    "trip": ("_month", "_hour", "_day_type", "_place", "_extra"),
    "transaction": ("_month", "_day", "_hour", "_kind", "_band"),
    "log": ("_day", "_hour", "_kind", "_extra", "_band"),
    "snapshot": ("_kind", "_band", "_extra"),
    "measurement": ("_month", "_day", "_kind"),
}
ROLLUPS: dict[str, dict[str, tuple[str, ...]]] = {
    "trip": {
        "month": ("_month",),
        "hour_day": ("_hour", "_day_type"),
        "place_band": ("_place", "_day_type", "_extra"),
    },
    "transaction": {"day": ("_month", "_day"), "type": ("_kind",), "band": ("_band",), "total": ()},
    "log": {"hour_level": ("_day", "_hour", "_kind"), "template": ("_kind", "_band")},
    "snapshot": {},
    "measurement": {
        "month": ("_month", "_kind"),
        "kind": ("_kind",),
        "element_day": ("_day", "_kind"),
    },
}
# ROW_GRAINS are grains read from the rows, not from the base: the trip base holds no calendar
# day, and a day cell keeps no hour or place, so enrichment by date (weather) joins on it.
ROW_GRAINS: dict[str, dict[str, tuple[str, ...]]] = {"trip": {"day": ("_day", "_day_type")}}
# PLACE_HOUR is the trip grain place x date x hour, read from the rows, for the forecast and the
# anomaly finders. It holds only the rows, the clean rows and the distance and duration sums.
# HOURLY_GRAINS are summed from its full cells in the same pass: place_day keeps a calendar day
# per place and day or night band, for the guidance pairs and their weekly reads.
PLACE_HOUR = "place_hour_day"
PLACE_HOUR_KEYS = ("_day", "_day_type", "_place", "_hour", "_extra")
HOURLY_GRAINS: dict[str, dict[str, tuple[str, ...]]] = {
    "trip": {"place_day": ("_day", "_day_type", "_place", "_extra")}
}
PLACE_HOUR_SUMS = ("_duration",)
NO_BASE_DIGEST = ("trip", "transaction", "measurement")
# DIGEST_ROLLUPS are the rollups whose digests a story reads, per shape.
# A shape not named here digests every rollup.
DIGEST_ROLLUPS: dict[str, tuple[str, ...]] = {"trip": ("month",), "measurement": ("kind",)}
CENTROID = st.StructType(
    [st.StructField("m", st.DoubleType()), st.StructField("w", st.DoubleType())]
)
DIGEST = st.ArrayType(CENTROID)
SUMS = st.MapType(st.StringType(), st.DoubleType())
LONGS = st.MapType(st.StringType(), st.LongType())
DIGESTS = st.MapType(st.StringType(), DIGEST)


def count_if(cond: Column) -> Column:
    return sf.sum(sf.when(cond, 1).otherwise(0)).cast("long")


def label_counts(plan: Plan) -> list[Column]:
    outcome = sf.col("_outcome")
    card = text(plan.card)
    is_card = card == sf.lit(plan.card_value) if plan.card else sf.lit(False)
    is_cash = card == sf.lit(plan.cash_value) if plan.card else sf.lit(False)
    return [
        count_if(outcome).alias("outcome"),
        count_if(is_card).alias("card"),
        count_if(is_cash).alias("cash"),
    ]


def aggregates(plan: Plan, digests: bool = True) -> list[Column]:
    clean = sf.col("_clean")
    out = [sf.count(sf.lit(1)).cast("long").alias("rows"), count_if(clean).alias("clean_rows")]
    out += [count_if(sf.col("_impossible")).alias("impossible")]
    out += label_counts(plan)
    for i, m in enumerate(plan.measures):
        value = sf.when(clean, number(m))
        out += [sf.sum(value).alias(f"s{i}"), sf.count(value).cast("long").alias(f"n{i}")]
        if digests:
            out += [sf.percentile_approx(value, list(GRID), ACCURACY).alias(f"q{i}")]
        out += [count_if(number(m) > 0).alias(f"p{i}")]
        out += [sf.sum(sf.when(sf.col("_outcome"), value)).alias(f"o{i}")]
    out += [count_if(number(z) > 0).alias(f"z{i}") for i, z in enumerate(plan.positive)]
    out += [count_if(sf.col(f"`{e}`").isNull()).alias(f"e{i}") for i, e in enumerate(plan.empty)]
    out += [count_if(sf.col(f"_r{i}")).alias(f"r{i}") for i in range(len(plan.rules))]
    return out


def to_centroids(q: str, n: str) -> Column:
    centroids = [
        sf.struct(sf.col(q)[i].alias("m"), (sf.col(n) * w).alias("w"))
        for i, w in enumerate(WEIGHTS)
        if w > 0
    ]
    return sf.when((sf.col(n) > 0) & sf.col(q).isNotNull(), sf.array(*centroids)).otherwise(
        sf.array().cast(DIGEST)
    )


def group(
    df: DataFrame, plan: Plan, keys: tuple[str, ...], grain: str, digests: bool = True
) -> DataFrame:
    out = df.groupBy("_part", *keys).agg(*aggregates(plan, digests))
    for i in range(len(plan.measures)):
        d = to_centroids(f"q{i}", f"n{i}") if digests else sf.array().cast(DIGEST)
        out = out.withColumn(f"d{i}", d).drop(f"q{i}")
    return finish(out, grain)


def finish(out: DataFrame, grain: str) -> DataFrame:
    for k in KEYS:
        if k not in out.columns:
            out = out.withColumn(k, sf.lit(-1) if k == "_hour" else sf.lit(""))
    return out.withColumn("grain", sf.lit(grain))


def build_base(df: DataFrame, plan: Plan) -> DataFrame:
    """build_base is the shape's base grain; a trip or transaction cell keeps no digest.

    A trip cell is one month, hour, day type, place and band, and a transaction cell one day, hour,
    type and band: millions of cells over years of data, so a digest per cell costs more than the
    rest of the cube. Their rollups carry digests from the rows.
    """
    if plan.shape in NO_BASE_DIGEST:
        return group(df, plan, BASE_KEYS[plan.shape], "base", digests=False)
    if plan.shape != "snapshot":
        return group(df, plan, BASE_KEYS[plan.shape], "base")
    parts = [
        group(
            df.withColumn("_kind", sf.lit(plan.tenure)).withColumn("_band", sf.col("_extra")),
            plan,
            ("_kind", "_band"),
            "base",
        )
    ]
    for s in plan.segments:
        one = df.withColumn("_kind", sf.lit(s)).withColumn("_band", text(s))
        parts.append(group(one, plan, BASE_KEYS["snapshot"], "segment"))
    return reduce(lambda a, b: a.unionByName(b, allowMissingColumns=True), parts)


def summed(columns: list[str]) -> list[str]:
    return [x for x in columns if x in COUNTS or (x[:1] in SUMMED and x[1:].isdigit())]


def roll_up(
    base: DataFrame, plan: Plan, grain: str, keys: tuple[str, ...], digests: DataFrame | None
) -> DataFrame:
    on = ["_part", *keys]
    out = base.groupBy(*on).agg(*[sf.sum(x).alias(x) for x in summed(base.columns)])
    for i in range(len(plan.measures)):
        if digests is not None:
            out = out.join(digests.select(*on, f"d{i}"), on, "left")
        else:
            out = out.withColumn(f"d{i}", sf.lit(None).cast(DIGEST))
        out = out.withColumn(f"d{i}", sf.coalesce(sf.col(f"d{i}"), sf.array().cast(DIGEST)))
    return finish(out, grain)


def set_id(columns: list[str], keys: tuple[str, ...]) -> int:
    """set_id is Spark's grouping id of one set: a 1 bit for each column the set leaves out."""
    width = len(columns)
    return sum(
        1 << (width - 1 - i) for i, c in enumerate(columns) if c != "_part" and c not in keys
    )


def rollup_digests(rows: DataFrame, plan: Plan) -> dict[str, DataFrame]:
    """rollup_digests builds each rollup's digests from the rows, in one pass over grouping sets."""
    read = DIGEST_ROLLUPS.get(plan.shape)
    sets = {g: k for g, k in ROLLUPS[plan.shape].items() if read is None or g in read}
    if not sets or not plan.measures:
        return {}
    columns = ["_part", *dict.fromkeys(k for keys in sets.values() for k in keys)]
    spec = ", ".join("(" + ", ".join(["_part", *keys]) + ")" for keys in sets.values())
    view = f"cube_rows_{plan.dataset}"
    rows.select(
        *columns, "_clean", *[number(m).alias(f"_m{i}") for i, m in enumerate(plan.measures)]
    ).createOrReplaceTempView(view)
    sql_aggs = []
    for i in range(len(plan.measures)):
        value = f"IF(_clean, _m{i}, NULL)"
        grid = ", ".join(str(g) for g in GRID)
        sql_aggs += [
            f"percentile_approx({value}, array({grid}), {ACCURACY}) AS q{i}",
            f"CAST(count({value}) AS BIGINT) AS n{i}",
        ]
    cols = ", ".join(columns)
    query = f"SELECT {cols}, grouping_id() AS _g, {', '.join(sql_aggs)} FROM {view}"
    out = rows.sparkSession.sql(f"{query} GROUP BY GROUPING SETS ({spec})").cache()
    result = {}
    for grain, keys in sets.items():
        one = out.where(sf.col("_g") == set_id(columns, keys))
        for i in range(len(plan.measures)):
            one = one.withColumn(f"d{i}", to_centroids(f"q{i}", f"n{i}"))
        result[grain] = one.select("_part", *keys, *[f"d{i}" for i in range(len(plan.measures))])
    return result


def rollups(base: DataFrame, rows: DataFrame, plan: Plan) -> list[DataFrame]:
    cells = base.where(sf.col("grain") == "base")
    digests = rollup_digests(rows, plan)
    out = [roll_up(cells, plan, g, keys, digests.get(g)) for g, keys in ROLLUPS[plan.shape].items()]
    for grain, keys in ROW_GRAINS.get(plan.shape, {}).items():
        out.append(group(rows, plan, keys, grain, digests=False))
    hourly_grains = HOURLY_GRAINS.get(plan.shape, {})
    if hourly_grains:
        hourly = group(rows, plan, PLACE_HOUR_KEYS, PLACE_HOUR, digests=False).cache()
        out += [roll_up(hourly, plan, g, keys, None) for g, keys in hourly_grains.items()]
        if plan.place:
            out.append(hourly)
    return out


def named_map(prefix: str, names: tuple[str, ...], kind: st.DataType, zero: Column) -> Column:
    if not names:
        return sf.create_map().cast(st.MapType(st.StringType(), kind))
    pairs = [
        x
        for i, n in enumerate(names)
        for x in (sf.lit(n), sf.coalesce(sf.col(f"{prefix}{i}"), zero))
    ]
    return sf.create_map(*pairs)


def place_hour_only(value: Column, kind: st.DataType) -> Column:
    """place_hour_only empties a column the place_hour_day grain does not hold."""
    empty = sf.lit(None) if not isinstance(kind, st.MapType) else sf.create_map()
    return sf.when(sf.col("grain") == PLACE_HOUR, empty.cast(kind)).otherwise(value)


def place_hour_sums(sums: Column, plan: Plan) -> Column:
    keep = [m for m in (plan.distance, *PLACE_HOUR_SUMS) if m and m in plan.measures]
    kept = sf.map_filter(sums, lambda k, _: k.isin(*keep)) if keep else sf.create_map()
    return sf.when(sf.col("grain") == PLACE_HOUR, kept.cast(SUMS)).otherwise(sums)


def to_rows(cube: DataFrame, plan: Plan) -> DataFrame:
    rules = tuple(r.name for r in plan.rules)
    for name in ("outcome", "card", "cash", "clean_rows", "impossible"):
        if name not in cube.columns:
            cube = cube.withColumn(name, sf.lit(0))
    counts = [
        sf.col(k).cast("long")
        if k in ("rows", "clean_rows")
        else place_hour_only(sf.col(k).cast("long"), st.LongType())
        for k in COUNTS
    ]
    maps = [
        (named_map("n", plan.measures, st.LongType(), sf.lit(0)), LONGS, "counts"),
        (named_map("p", plan.measures, st.LongType(), sf.lit(0)), LONGS, "positives"),
        (named_map("z", plan.positive, st.LongType(), sf.lit(0)), LONGS, "above_zero"),
        (named_map("o", plan.measures, st.DoubleType(), sf.lit(0.0)), SUMS, "outcome_sums"),
        (named_map("e", plan.empty, st.LongType(), sf.lit(0)), LONGS, "empties"),
        (named_map("r", rules, st.LongType(), sf.lit(0)), LONGS, "rules"),
        (named_map("d", plan.measures, DIGEST, sf.array().cast(DIGEST)), DIGESTS, "digests"),
    ]
    sums = named_map("s", plan.measures, st.DoubleType(), sf.lit(0.0))
    return cube.select(
        sf.lit(plan.version).cast("int").alias("_dataset_version"),
        sf.col("_part"),
        sf.col("grain"),
        *[sf.col(k).alias(k[1:]) for k in KEYS if k != "_hour"],
        sf.col("_hour").cast("int").alias("hour"),
        *[c.alias(k) for c, k in zip(counts, COUNTS, strict=True)],
        place_hour_sums(sums, plan).alias("sums"),
        *[place_hour_only(m, kind).alias(name) for m, kind, name in maps],
    )
