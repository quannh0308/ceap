import csv
from datetime import date

from pyspark.sql import SparkSession

from ceap_jobs.features.job import FeatureProgram, build_features
from tests.gaps.conftest import FIXTURES, ingest_fixture, template_dir

RUN_DAY = date(2027, 1, 1)


def fraud_program(dataset_label: str) -> FeatureProgram:
    sql = (template_dir("fraud-check") / "features.sql").read_text(encoding="utf-8")
    return FeatureProgram(
        program="fraud-check",
        dataset="paysim",
        features_sql=sql,
        label="is_fraud",
        dataset_label=dataset_label,
        catalog="local",
        namespace="ceap",
    )


def count_frauds() -> int:
    with (FIXTURES / "paysim.csv").open(encoding="utf-8") as f:
        return sum(1 for r in csv.DictReader(f) if r["isFraud"] == "1")


def test_fraud_risk_takes_its_label_from_the_dataset_column(spark: SparkSession) -> None:
    ingest_fixture(spark, "paysim")
    features = build_features(spark, fraud_program("is_fraud"), RUN_DAY)
    rows = features.collect()
    assert len({r["action_id"] for r in rows}) == 5000
    assert len({r["action_id"] for r in rows if r["label"] == 1}) == count_frauds() > 0
    assert {"action_id", "gap_id", "action_time", "avg_amount", "day"} <= set(features.columns)
    assert "is_fraud" not in features.columns
    assert all(r["action_id"] == r["gap_id"] for r in rows)
