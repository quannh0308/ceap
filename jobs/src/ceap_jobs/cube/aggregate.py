from functools import reduce

from pyspark.sql import Column, DataFrame
from pyspark.sql import functions as sf
from pyspark.sql import types as st

from ceap_jobs.cube.digest import GRID, merge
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
}
ROLLUPS: dict[str, dict[str, tuple[str, ...]]] = {
    "trip": {
        "month": ("_month",),
        "hour_day": ("_hour", "_day_type"),
        "place_band": ("_place", "_day_type", "_extra"),
    },
    "transaction": {"day": ("_month", "_day"), "type": ("_kind",), "band": ("_band",)},
    "log": {"hour_level": ("_day", "_hour", "_kind"), "template": ("_kind", "_band")},
    "snapshot": {},
}
DIGEST_KEYS: dict[str, tuple[str, ...]] = {"transaction": ("_month", "_kind", "_band")}
CENTROID = st.StructType(
    [st.StructField("m", st.DoubleType()), st.StructField("w", st.DoubleType())]
)
DIGEST = st.ArrayType(CENTROID)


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
    weights = [GRID[i + 1] - GRID[i] for i in range(len(GRID) - 1)]
    centroids = [
        sf.struct(((sf.col(q)[i] + sf.col(q)[i + 1]) / 2).alias("m"), (sf.col(n) * w).alias("w"))
        for i, w in enumerate(weights)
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
    """build_base is the shape's base grain; a transaction keeps its digests on a coarser grain.

    A transaction cell is one day, hour, type and band: millions of cells over years of data, so a
    digest per cell costs more than the rest of the cube. Its digests sit on month, type and band.
    """
    if plan.shape in DIGEST_KEYS:
        base = group(df, plan, BASE_KEYS[plan.shape], "base", digests=False)
        return base.unionByName(group(df, plan, DIGEST_KEYS[plan.shape], "digest"))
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


def merge_cells(cells: list[dict[str, float]]) -> list[dict[str, float]]:
    return [{"m": m, "w": w} for m, w in merge([(x["m"], x["w"]) for x in cells])]


MERGE = sf.udf(merge_cells, DIGEST)


def roll_up(
    base: DataFrame, plan: Plan, grain: str, keys: tuple[str, ...], digests: DataFrame
) -> DataFrame:
    on = ["_part", *keys]
    out = base.groupBy(*on).agg(*[sf.sum(x).alias(x) for x in summed(base.columns)])
    for i in range(len(plan.measures)):
        points = digests.select(*on, sf.explode(f"d{i}").alias("_c"))
        merged = points.groupBy(*on).agg(MERGE(sf.collect_list("_c")).alias(f"d{i}"))
        out = out.join(merged, on, "left")
        out = out.withColumn(f"d{i}", sf.coalesce(sf.col(f"d{i}"), sf.array().cast(DIGEST)))
    return finish(out, grain)


def rollups(base: DataFrame, plan: Plan) -> list[DataFrame]:
    cells = base.where(sf.col("grain") == "base")
    coarse = DIGEST_KEYS.get(plan.shape)
    out = []
    for g, keys in ROLLUPS[plan.shape].items():
        merged = cells
        if coarse is not None:
            merged = base.where(sf.col("grain") == "digest")
            if not set(keys) <= set(coarse):
                merged = merged.where(sf.lit(False))
        out.append(roll_up(cells, plan, g, keys, merged))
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


def to_rows(cube: DataFrame, plan: Plan) -> DataFrame:
    rules = tuple(r.name for r in plan.rules)
    for name in ("outcome", "card", "cash", "clean_rows", "impossible"):
        if name not in cube.columns:
            cube = cube.withColumn(name, sf.lit(0))
    return cube.select(
        sf.lit(plan.version).cast("int").alias("_dataset_version"),
        sf.col("_part"),
        sf.col("grain"),
        *[sf.col(k).alias(k[1:]) for k in KEYS if k != "_hour"],
        sf.col("_hour").cast("int").alias("hour"),
        *[sf.col(k).cast("long").alias(k) for k in COUNTS],
        named_map("s", plan.measures, st.DoubleType(), sf.lit(0.0)).alias("sums"),
        named_map("n", plan.measures, st.LongType(), sf.lit(0)).alias("counts"),
        named_map("p", plan.measures, st.LongType(), sf.lit(0)).alias("positives"),
        named_map("z", plan.positive, st.LongType(), sf.lit(0)).alias("above_zero"),
        named_map("o", plan.measures, st.DoubleType(), sf.lit(0.0)).alias("outcome_sums"),
        named_map("e", plan.empty, st.LongType(), sf.lit(0)).alias("empties"),
        named_map("r", rules, st.LongType(), sf.lit(0)).alias("rules"),
        named_map("d", plan.measures, DIGEST, sf.array().cast(DIGEST)).alias("digests"),
    )
