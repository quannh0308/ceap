import hashlib
from datetime import date

from pyspark.errors import AnalysisException, ParseException
from pyspark.sql import Column, DataFrame, SparkSession
from pyspark.sql import functions as sf

GAP_ID_LENGTH = 16
GAP_ID_SEPARATOR = "\n"
REQUIRED_COLUMNS = ("subject", "field")


class GapError(Exception):
    def __init__(self, code: str, message: str) -> None:
        super().__init__(f"{code}: {message}")
        self.code = code


def render_gap_sql(sql: str, snapshot_view: str, run_day: date) -> str:
    return sql.replace("{{dataset}}", snapshot_view).replace("{{run_day}}", run_day.isoformat())


def snapshot_dataset(spark: SparkSession, dataset: str, version: int, run_day: date) -> str:
    view = "snapshot_" + dataset.rsplit(".", 1)[-1]
    rows = spark.table(dataset).where(
        (sf.col("_dataset_version") == sf.lit(version))
        & (sf.col("_ingest_day") <= sf.lit(run_day).cast("date"))
    )
    rows.createOrReplaceTempView(view)
    return view


def compute_gap_id(program: str, subject: str, field: str) -> str:
    text = GAP_ID_SEPARATOR.join([program, subject, field])
    return hashlib.sha256(text.encode("utf-8")).hexdigest()[:GAP_ID_LENGTH]


def build_gap_id(program: str) -> Column:
    joined = sf.concat_ws(GAP_ID_SEPARATOR, sf.lit(program), sf.col("subject"), sf.col("field"))
    return sf.substring(sf.sha2(joined, 256), 1, GAP_ID_LENGTH)


def run_gap_sql(spark: SparkSession, sql: str) -> DataFrame:
    try:
        df = spark.sql(sql)
    except (AnalysisException, ParseException) as err:
        raise GapError("gap_sql_error", str(err).splitlines()[0]) from err
    return df


def check_gap_output(df: DataFrame, exclude: list[str]) -> None:
    types = dict(df.dtypes)
    for name in REQUIRED_COLUMNS:
        if name not in types:
            raise GapError("bad_gap_output", f"the SQL output has no {name} column")
    for name in exclude:
        if types.get(name) != "boolean":
            raise GapError("bad_gap_output", f"the exclude column {name} must be a boolean")


def find_gaps(spark: SparkSession, sql: str, program: str, exclude: list[str]) -> DataFrame:
    raw = run_gap_sql(spark, sql)
    check_gap_output(raw, exclude)
    detail = sf.col("detail").cast("string") if "detail" in raw.columns else sf.lit(None)
    flags = [sf.coalesce(sf.col(f"`{name}`"), sf.lit(False)).alias(name) for name in exclude]
    rows = raw.select(
        sf.col("subject").cast("string").alias("subject"),
        sf.col("field").cast("string").alias("field"),
        detail.cast("string").alias("detail"),
        *flags,
    ).where(sf.col("subject").isNotNull() & sf.col("field").isNotNull())
    rows = rows.withColumn("gap_id", build_gap_id(program))
    kept = sf.min(sf.struct("detail", "subject", "field", *exclude)).alias("row")
    return rows.groupBy("gap_id").agg(kept).select("gap_id", "row.*")
