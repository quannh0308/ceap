from dataclasses import dataclass
from datetime import date
from pathlib import Path

import pytest
import yaml
from pyspark.sql import SparkSession

from ceap_jobs.ingest.job import (
    add_ingest_columns,
    apply_column_types,
    infer_column_types,
    normalize_column_names,
    read_source,
    write_dataset,
)

ROOT = Path(__file__).parent.parent.parent.parent
FIXTURES = ROOT / "fixtures"
APPS = ROOT / "apps"
INGEST_DAY = date(2011, 1, 15)
SECOND_INGEST_DAY = date(2011, 2, 1)
SECOND_VERSION_ROWS = 10


def template_dir(name: str) -> Path:
    return APPS / name / "template"


@dataclass(frozen=True)
class Template:
    program: str
    dataset: str
    subject: str
    exclude: list[str]
    cooldown_days: int
    sql: str


def load_template(name: str) -> Template:
    spec = yaml.safe_load((template_dir(name) / "program.yaml").read_text(encoding="utf-8"))
    sql = (template_dir(name) / spec["gaps"]).read_text(encoding="utf-8")
    return Template(
        program=spec["program"],
        dataset=spec["dataset"],
        subject=spec["subject"],
        exclude=list(spec["eligibility"]["exclude"]),
        cooldown_days=int(spec["eligibility"].get("cooldown_days", 0)),
        sql=sql.replace("{{subject}}", spec["subject"]),
    )


def ingest_fixture(spark: SparkSession, name: str) -> str:
    df = read_source(spark, str(FIXTURES / f"{name}.csv"), "csv")
    df = df.toDF(*normalize_column_names(df.columns))
    df = apply_column_types(df, infer_column_types(df))
    table = f"local.ceap.ds_{name}"
    write_dataset(add_ingest_columns(df, 1, INGEST_DAY, name), table, 1)
    second = add_ingest_columns(df.limit(SECOND_VERSION_ROWS), 2, SECOND_INGEST_DAY, name)
    write_dataset(second, table, 2)
    return table


@pytest.fixture(scope="session")
def datasets(spark: SparkSession) -> dict[str, str]:
    return {name: ingest_fixture(spark, name) for name in ("online_retail", "olist_orders")}
