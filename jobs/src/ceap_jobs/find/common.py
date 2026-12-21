import argparse
import json
from dataclasses import dataclass
from datetime import UTC, datetime
from typing import Any, Protocol

from py4j.protocol import Py4JJavaError  # type: ignore[import-untyped]
from pyspark.errors import AnalysisException
from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf
from pyspark.sql import types as st

from ceap_jobs.names import check_dataset_id
from ceap_jobs.session import Catalog, build_session

NAMESPACE = "ceap"
CUBE_SUFFIX = "__cube"
PROFILES_SUFFIX = "__profiles"
HYPOTHESES_SUFFIX = "__hypotheses"
FIND_PREFIX = "__find_"
RUN_PREFIX = "MODELRUN#"
FINDERS = ("forecast", "segments", "anomalies", "changes")
MEMBER_FINDERS = ("segments", "anomalies")
VERSION = "_dataset_version"

Columns = tuple[tuple[str, str], ...]

STAMP: Columns = (
    (VERSION, "int"),
    ("finder", "string"),
    ("run_id", "string"),
    ("judge_name", "string"),
    ("judge_value", "double"),
    ("judge_bar", "double"),
    ("judge_passed", "boolean"),
    ("code_version", "string"),
    ("written_at", "timestamp"),
)

BODIES: dict[str, Columns] = {
    "forecast": (
        ("measure", "string"),
        ("series", "string"),
        ("grain", "string"),
        ("method", "string"),
        ("band", "string"),
        ("origin", "timestamp"),
        ("at", "timestamp"),
        ("value", "double"),
        ("low", "double"),
        ("high", "double"),
        ("baseline", "double"),
        ("peak", "boolean"),
    ),
    "segments": (
        ("row_kind", "string"),
        ("entity_kind", "string"),
        ("group_id", "int"),
        ("k", "int"),
        ("size", "bigint"),
        ("centre", "string"),
        ("name", "string"),
        ("entity_key", "string"),
    ),
    "anomalies": (
        ("row_kind", "string"),
        ("series", "string"),
        ("at", "timestamp"),
        ("entity_kind", "string"),
        ("entity_key", "string"),
        ("value", "double"),
        ("expected", "double"),
        ("score", "double"),
        ("flagged", "bigint"),
        ("eligible", "bigint"),
        ("sparse", "bigint"),
        ("label_share", "double"),
        ("overall_share", "double"),
    ),
    "changes": (
        ("row_kind", "string"),
        ("measure", "string"),
        ("grain", "string"),
        ("at", "date"),
        ("before", "double"),
        ("after", "double"),
        ("dimension", "string"),
        ("value", "string"),
        ("part", "double"),
        ("sum_check", "double"),
    ),
    "hypotheses": (
        ("hypothesis_id", "string"),
        ("claim", "string"),
        ("kind", "string"),
        ("checks", "string"),
        ("verdict", "string"),
        ("effect", "double"),
        ("min_effect", "double"),
        ("text", "string"),
        ("reason", "string"),
        ("novel", "boolean"),
        ("model_id", "string"),
    ),
}

BODIES["forecast_replay"] = BODIES["forecast"]

PROFILE_COLUMNS: Columns = (
    (VERSION, "int"),
    ("run_id", "string"),
    ("entity_kind", "string"),
    ("entity_key", "string"),
    ("measure", "string"),
    ("value", "double"),
    ("code_version", "string"),
    ("written_at", "timestamp"),
)


class StateTable(Protocol):
    def put_item(self, **kwargs: Any) -> Any: ...


@dataclass(frozen=True)
class Judge:
    name: str
    value: float
    bar: float
    passed: bool

    @staticmethod
    def at_least(name: str, value: float, bar: float) -> "Judge":
        return Judge(name, value, bar, value >= bar)

    @staticmethod
    def at_most(name: str, value: float, bar: float) -> "Judge":
        return Judge(name, value, bar, value <= bar)


@dataclass(frozen=True)
class Run:
    dataset: str
    version: int
    finder: str
    run_id: str
    code_version: str
    catalog: str
    personal_catalog: str
    state_table: str
    personal: bool


def finder_columns(finder: str) -> Columns:
    return STAMP + BODIES[finder]


TYPES: dict[str, st.DataType] = {
    "int": st.IntegerType(),
    "bigint": st.LongType(),
    "double": st.DoubleType(),
    "string": st.StringType(),
    "boolean": st.BooleanType(),
    "timestamp": st.TimestampType(),
    "date": st.DateType(),
}


def spark_schema(columns: Columns) -> st.StructType:
    return st.StructType([st.StructField(n, TYPES[t], True) for n, t in columns])


def finder_table(catalog: str, dataset: str, finder: str) -> str:
    suffix = HYPOTHESES_SUFFIX if finder == "hypotheses" else FIND_PREFIX + finder
    return f"{catalog}.{NAMESPACE}.ds_{dataset}{suffix}"


def profiles_table(run: Run) -> str:
    catalog = run.personal_catalog if run.personal else run.catalog
    return f"{catalog}.{NAMESPACE}.ds_{run.dataset}{PROFILES_SUFFIX}"


def parse_run(argv: list[str], finder: str) -> tuple[Run, argparse.Namespace]:
    parser = argparse.ArgumentParser(prog=f"ceap-{finder}")
    parser.add_argument("--dataset_id", required=True)
    parser.add_argument("--dataset_version", type=int, required=True)
    parser.add_argument("--run_id", required=True)
    parser.add_argument("--personal_key", default="false")
    parser.add_argument("--state_table", required=True)
    parser.add_argument("--code_version", default="")
    parser.add_argument("--catalog", default="s3tablescatalog")
    parser.add_argument("--catalog_id")
    parser.add_argument("--personal_catalog", default="personal")
    parser.add_argument("--personal_catalog_id")
    parser.add_argument("--warehouse")
    parser.add_argument("--artifacts_bucket", default="")
    args, _ = parser.parse_known_args(argv)
    check_dataset_id(args.dataset_id)
    run = Run(
        dataset=args.dataset_id,
        version=args.dataset_version,
        finder=finder,
        run_id=args.run_id,
        code_version=args.code_version,
        catalog=args.catalog,
        personal_catalog=args.personal_catalog,
        state_table=args.state_table,
        personal=args.personal_key == "true",
    )
    return run, args


def open_session(run: Run, args: argparse.Namespace) -> SparkSession:
    return build_session(
        f"ceap-{run.finder}",
        Catalog(run.catalog, args.catalog_id, args.warehouse),
        Catalog(run.personal_catalog, args.personal_catalog_id, args.warehouse),
    )


def read_grain(spark: SparkSession, run: Run, grain: str) -> DataFrame:
    cube = f"{run.catalog}.{NAMESPACE}.ds_{run.dataset}{CUBE_SUFFIX}"
    return spark.table(cube).where((sf.col(VERSION) == run.version) & (sf.col("grain") == grain))


def read_profiles(spark: SparkSession, run: Run) -> DataFrame:
    return spark.table(profiles_table(run)).where(sf.col(VERSION) == run.version)


def conform(df: DataFrame, columns: Columns) -> DataFrame:
    have = set(df.columns)
    return df.select(
        *[(sf.col(n) if n in have else sf.lit(None)).cast(t).alias(n) for n, t in columns]
    )


def stamp(df: DataFrame, run: Run, judge: Judge, at: datetime) -> DataFrame:
    values: dict[str, Any] = {
        VERSION: run.version,
        "finder": run.finder,
        "run_id": run.run_id,
        "judge_name": judge.name,
        "judge_value": judge.value,
        "judge_bar": judge.bar,
        "judge_passed": judge.passed,
        "code_version": run.code_version,
        "written_at": at,
    }
    return df.select(*[sf.lit(v).alias(k) for k, v in values.items()], *df.columns)


def write_table(spark: SparkSession, df: DataFrame, table: str) -> None:
    if not spark.catalog.tableExists(table):
        try:
            df.limit(0).writeTo(table).using("iceberg").partitionedBy(sf.col(VERSION)).create()
        except (AnalysisException, Py4JJavaError):
            if not spark.catalog.tableExists(table):
                raise
    df.writeTo(table).overwritePartitions()


def write_finder(spark: SparkSession, df: DataFrame, run: Run, judge: Judge) -> int:
    at = datetime.now(UTC)
    out = conform(stamp(df, run, judge, at), finder_columns(run.finder)).cache()
    if run.personal and run.finder in MEMBER_FINDERS:
        write_table(spark, out, finder_table(run.personal_catalog, run.dataset, run.finder))
        out = out.where(sf.col("entity_key").isNull())
    write_table(spark, out, finder_table(run.catalog, run.dataset, run.finder))
    return out.count()


def write_profiles(spark: SparkSession, df: DataFrame, run: Run) -> int:
    at = datetime.now(UTC)
    values = df.withColumn(VERSION, sf.lit(run.version)).withColumn("run_id", sf.lit(run.run_id))
    values = values.withColumn("code_version", sf.lit(run.code_version))
    out = conform(values.withColumn("written_at", sf.lit(at)), PROFILE_COLUMNS)
    write_table(spark, out, profiles_table(run))
    return out.count()


def run_item(
    run: Run, judge: Judge | None, rows: int, at: datetime, skip: str = ""
) -> dict[str, Any]:
    stamp_text = at.strftime("%Y-%m-%dT%H:%M:%SZ")
    body: dict[str, Any] = {
        "dataset": run.dataset,
        "version": run.version,
        "finder": run.finder,
        "runId": run.run_id,
        "rows": rows,
        "codeVersion": run.code_version,
        "at": stamp_text,
        "state": "skipped" if skip else "succeeded",
    }
    if judge is not None:
        body["judge"] = {
            "name": judge.name,
            "value": judge.value,
            "bar": judge.bar,
            "passed": judge.passed,
        }
    if skip:
        body["skip"] = skip
    return {
        "pk": {"S": f"{RUN_PREFIX}{run.dataset}"},
        "sk": {"S": f"VERSION#{run.version:06d}#{run.finder}#{run.run_id}"},
        "body": {"S": json.dumps(body, sort_keys=True)},
        "at": {"S": stamp_text},
    }


def record_run(
    db: StateTable, run: Run, judge: Judge | None, rows: int, skip: str = ""
) -> dict[str, Any]:
    item = run_item(run, judge, rows, datetime.now(UTC), skip)
    db.put_item(TableName=run.state_table, Item=item)
    return item
