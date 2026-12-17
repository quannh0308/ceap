import pytest
from pyspark.sql import SparkSession

from ceap_jobs.ingest.job import main as ingest_main
from ceap_jobs.profile import job
from ceap_jobs.profile.job import profile_columns, profile_version, read_metadata
from tests.ingest.test_job import FIXTURES

TABLE = "local.ceap.ds_retail_meta"


@pytest.fixture(scope="module")
def retail(spark: SparkSession) -> str:
    base = ["--dataset_id", "retail_meta", "--dataset_version", "1", "--catalog", "local"]
    source = ["--source_uri", str(FIXTURES / "online_retail.csv"), "--format", "csv"]
    assert ingest_main([*base, *source]) == 3000
    return TABLE


def test_metadata_rows_and_nulls_equal_an_exact_profile(spark: SparkSession, retail: str) -> None:
    df = spark.table(retail).where("_dataset_version = 1")
    exact = {p.column_name: p for p in profile_columns(df)}
    meta = read_metadata(spark, retail, 1, list(exact))
    assert meta is not None
    assert meta.rows == 3000
    assert meta.bytes > 0
    assert meta.nulls == {name: p.null_count for name, p in exact.items()}
    assert read_metadata(spark, retail, 9, list(exact)) == job.Metadata(0, 0, {})


def test_a_table_partitioned_by_day_only_keeps_the_exact_path(spark: SparkSession) -> None:
    spark.sql(
        "CREATE TABLE local.ceap.ds_old (x string, _ingest_day date, _dataset_version int) "
        "USING iceberg PARTITIONED BY (_ingest_day)"
    )
    spark.sql("INSERT INTO local.ceap.ds_old VALUES ('a', DATE'2026-01-01', 1)")
    assert read_metadata(spark, "local.ceap.ds_old", 1, ["x"]) is None
    spark.sql("CREATE TABLE local.ceap.ds_flat (x string, _dataset_version int) USING iceberg")
    assert read_metadata(spark, "local.ceap.ds_flat", 1, ["x"]) is None


def test_a_big_version_reads_top_values_from_the_sample(
    spark: SparkSession, retail: str, monkeypatch: pytest.MonkeyPatch
) -> None:
    exact, _ = profile_version(spark, retail, 1)
    assert all(p.estimate_note is None for p in exact)
    monkeypatch.setattr(job, "EXACT_ROWS", 0)
    monkeypatch.setattr(job, "EXACT_BYTES", 0)
    big, _ = profile_version(spark, retail, 1)
    by_name = {p.column_name: p for p in big}
    for p in exact:
        got = by_name[p.column_name]
        assert (got.row_count, got.null_count, got.distinct_count) == (
            p.row_count,
            p.null_count,
            p.distinct_count,
        )
        assert got.top_values == p.top_values
        assert got.histogram == p.histogram
        assert got.estimate_note is not None
        assert "3,000 row sample" in got.estimate_note


def test_a_numeric_column_empty_in_the_sample_gets_no_histogram(spark: SparkSession) -> None:
    sample = spark.createDataFrame([(1.0, None), (2.0, None)], "fare double, fee double")
    full = profile_columns(
        spark.createDataFrame([(1.0, 0.5), (2.0, None)], "fare double, fee double")
    )
    by_name = {p.column_name: p for p in job.add_charts(sample, full)}
    assert by_name["fare"].histogram is not None
    assert by_name["fee"].histogram is None
