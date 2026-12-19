import pandas as pd
from pyspark.sql import Column, DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.cube.frame import hour_band
from ceap_jobs.find.changes.find import Frames
from ceap_jobs.find.changes.roles import SUM_PREFIX, Roles
from ceap_jobs.find.common import CUBE_SUFFIX, NAMESPACE, VERSION, Run, read_grain

COUNTS = ("rows", "clean_rows", "outcome")
PAYMENTS = ("card", "cash")


def cube_table(run: Run) -> str:
    return f"{run.catalog}.{NAMESPACE}.ds_{run.dataset}{CUBE_SUFFIX}"


def grains_of(spark: SparkSession, run: Run) -> set[str]:
    cube = spark.table(cube_table(run)).where(sf.col(VERSION) == run.version)
    return {str(r["grain"]) for r in cube.select("grain").distinct().collect()}


def sum_keys_of(cells: DataFrame) -> set[str]:
    keys = cells.select(sf.explode(sf.map_keys("sums")).alias("k")).distinct().collect()
    return {str(r["k"]) for r in keys}


def value_of(cells: DataFrame, column: str) -> Column:
    if column == "hour_band":
        return hour_band(sf.col("hour"))
    if column not in cells.columns:
        return sf.lit("")
    return sf.coalesce(sf.col(column).cast("string"), sf.lit(""))


def to_pandas(df: DataFrame) -> pd.DataFrame:
    out = df.toPandas()
    out["day"] = pd.to_datetime(out["day"], format="%Y-%m-%d", errors="coerce")
    out = out.dropna(subset=["day"])
    return out.assign(value=out["value"].astype(str))


def collect(cells: DataFrame, value: Column, roles: Roles) -> pd.DataFrame:
    counts = [sf.sum(sf.col(c).cast("double")).alias(c) for c in COUNTS if c in cells.columns]
    sums = [
        sf.sum(sf.coalesce(sf.col("sums")[k], sf.lit(0.0))).alias(SUM_PREFIX + k)
        for k in roles.sum_keys()
    ]
    dated = cells.where(sf.col("day") != "").withColumn("value", value)
    return to_pandas(dated.groupBy("day", "value").agg(*counts, *sums))


def payment_frame(cells: DataFrame) -> pd.DataFrame | None:
    if not all(c in cells.columns for c in PAYMENTS):
        return None
    by_day = (
        cells.where(sf.col("day") != "")
        .groupBy("day")
        .agg(*[sf.sum(sf.col(c).cast("double")).alias(c) for c in ("rows", *PAYMENTS)])
    )
    frame = by_day.toPandas()
    if frame.empty or float(frame[list(PAYMENTS)].to_numpy().sum()) <= 0:
        return None
    frame = frame.assign(other=frame["rows"] - frame["card"] - frame["cash"]).drop(columns="rows")
    long = frame.melt(
        id_vars=["day"], value_vars=[*PAYMENTS, "other"], var_name="value", value_name="rows"
    )
    long["day"] = pd.to_datetime(long["day"], format="%Y-%m-%d", errors="coerce")
    return long.dropna(subset=["day"])


def read_frames(spark: SparkSession, run: Run, roles: Roles) -> Frames:
    grains = {roles.total_grain, *(d.grain for d in roles.dimensions)}
    cells = {g: read_grain(spark, run, g) for g in grains}
    total = collect(cells[roles.total_grain], sf.lit(""), roles)
    dims: dict[str, pd.DataFrame] = {}
    for dim in roles.dimensions:
        if dim.column == "payment":
            frame = payment_frame(cells[dim.grain])
        else:
            frame = collect(cells[dim.grain], value_of(cells[dim.grain], dim.column), roles)
        if frame is not None and not frame.empty:
            dims[dim.name] = frame
    return Frames(total, dims)
