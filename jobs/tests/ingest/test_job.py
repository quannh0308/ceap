from datetime import date
from pathlib import Path

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.ingest import job
from ceap_jobs.ingest.job import (
    IngestError,
    add_ingest_columns,
    apply_column_types,
    infer_column_types,
    main,
    normalize_column_names,
    read_source,
    write_dataset,
)

FIXTURES = Path(__file__).parent.parent.parent.parent / "fixtures"


def write_file(tmp_path: Path, text: str | bytes, name: str = "data.csv") -> str:
    path = tmp_path / name
    if isinstance(text, bytes):
        path.write_bytes(text)
    else:
        path.write_text(text, encoding="utf-8")
    return str(path)


@pytest.mark.parametrize(
    ("raw", "want"),
    [
        (["Customer ID", "InvoiceDate"], ["customer_id", "invoice_date"]),
        (["StockCode", "nameOrig", "isFraud"], ["stock_code", "name_orig", "is_fraud"]),
        (["a", "A", "a "], ["a", "a_2", "a_3"]),
        (
            ["HTTPStatus", "2nd value", "", "--"],
            ["http_status", "c_2nd_value", "column", "column_2"],
        ),
        (["x", "x_2", "x"], ["x", "x_2", "x_3"]),
    ],
)
def test_normalize_column_names(raw: list[str], want: list[str]) -> None:
    assert normalize_column_names(raw) == want


def test_infer_column_types(spark: SparkSession) -> None:
    rows = [
        ("1", "1.5", "2010-12-01 07:45:00", "true", "abc", "", "13085.0"),
        ("-2", "3", "2011-01-02 10:00:00", "false", "1", "", ""),
        ("", "", "", "", "", "", "12346.0"),
    ]
    df = spark.createDataFrame(rows, ["i", "d", "t", "b", "s", "e", "c"])
    assert infer_column_types(df) == {
        "i": "bigint",
        "d": "double",
        "t": "timestamp",
        "b": "boolean",
        "s": "string",
        "e": "string",
        "c": "double",
    }


def test_inferred_types_cast_every_value(spark: SparkSession) -> None:
    df = read_source(spark, str(FIXTURES / "online_retail.csv"), "csv")
    df = df.toDF(*normalize_column_names(df.columns))
    types = infer_column_types(df)
    typed = apply_column_types(df, types)
    for name in df.columns:
        raw_present = df.filter(f"trim(`{name}`) != ''").count()
        assert typed.filter(typed[name].isNotNull()).count() == raw_present, name
    assert types["quantity"] == "bigint"
    assert types["invoice_date"] == "timestamp"
    assert types["price"] == "double"


def test_read_source_rejects_numeric_header(spark: SparkSession, tmp_path: Path) -> None:
    with pytest.raises(IngestError, match="no header row"):
        read_source(spark, write_file(tmp_path, "1,2\n3,4\n"), "csv")


def test_read_source_rejects_empty_file(spark: SparkSession, tmp_path: Path) -> None:
    with pytest.raises(IngestError, match="no header row"):
        read_source(spark, write_file(tmp_path, ""), "csv")


QUOTED_TEXT = 'id,comment\n1,"two\nlines"\n2,"said ""hi"""\n'


def test_read_source_keeps_quoted_line_breaks(spark: SparkSession, tmp_path: Path) -> None:
    rows = read_source(spark, write_file(tmp_path, QUOTED_TEXT), "csv").collect()
    assert [(r["id"], r["comment"]) for r in rows] == [("1", "two\nlines"), ("2", 'said "hi"')]


def test_read_source_reads_large_files_by_line(
    spark: SparkSession, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setattr(job, "MULTILINE_MAX_BYTES", 0)
    assert read_source(spark, write_file(tmp_path, QUOTED_TEXT), "csv").count() == 3


def test_read_source_reads_parquet(spark: SparkSession, tmp_path: Path) -> None:
    out = str(tmp_path / "p")
    spark.createDataFrame([(1, "a")], ["Id", "Name"]).write.parquet(out)
    assert read_source(spark, out, "parquet").columns == ["id", "name"]


def test_add_ingest_columns(spark: SparkSession) -> None:
    df = add_ingest_columns(
        spark.createDataFrame([("a",)], ["x"]), 3, date(2026, 12, 9), "s3://b/k"
    )
    row = df.first()
    assert row is not None
    assert row.asDict() == {
        "x": "a",
        "_ingest_day": date(2026, 12, 9),
        "_dataset_version": 3,
        "_source_file": "s3://b/k",
    }
    assert dict(df.dtypes)["_dataset_version"] == "int"


def test_write_dataset_rerun_replaces_only_that_version(spark: SparkSession) -> None:
    table = "local.ceap.ds_rerun"
    day = date(2026, 12, 9)
    first = spark.createDataFrame([("a",), ("b",)], ["x"])
    second = spark.createDataFrame([("c",)], ["x"])
    assert write_dataset(add_ingest_columns(first, 1, day, "f1"), table, 1) == 2
    assert write_dataset(add_ingest_columns(second, 2, day, "f2"), table, 2) == 1
    assert write_dataset(add_ingest_columns(second, 2, day, "f2"), table, 2) == 1
    rows = spark.table(table).orderBy("x").collect()
    assert [(r.x, r._dataset_version) for r in rows] == [("a", 1), ("b", 1), ("c", 2)]


def test_write_dataset_takes_a_later_version_in_another_column_order(spark: SparkSession) -> None:
    table = "local.ceap.ds_reorder"
    day = date(2026, 12, 9)
    first = add_ingest_columns(spark.createDataFrame([("a",)], ["x"]), 1, day, "f1")
    assert write_dataset(first, table, 1) == 1
    later = add_ingest_columns(spark.createDataFrame([("b",)], ["x"]), 2, day, "f2")
    assert (
        write_dataset(
            later.select("x", "_source_file", "_ingest_day", "_dataset_version"), table, 2
        )
        == 1
    )


def run_main(source: str, dataset: str, fmt: str = "csv") -> int:
    argv = ["--dataset_id", dataset, "--dataset_version", "1", "--source_uri", source]
    return main([*argv, "--format", fmt, "--catalog", "local", "--JOB_NAME", "x"])


def test_main_ingests_retail_fixture(spark: SparkSession) -> None:
    assert run_main(str(FIXTURES / "online_retail.csv"), "retail") == 3000
    table = spark.table("local.ceap.ds_retail")
    assert table.columns[:3] == ["invoice", "stock_code", "description"]
    assert table.filter("description IS NULL").count() == 60


@pytest.mark.parametrize(
    ("content", "reason"),
    [
        (b"a,b\n", "no data rows"),
        (b"a,b\n1,\xff\xfe\n", "not valid UTF-8"),
        (b"", "no header row"),
    ],
)
def test_main_fails_with_reason(tmp_path: Path, content: bytes, reason: str) -> None:
    with pytest.raises(IngestError, match=reason):
        run_main(write_file(tmp_path, content), "bad")
