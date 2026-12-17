import json
from datetime import datetime
from pathlib import Path
from typing import Any

import pytest
from pyspark.sql import SparkSession

from ceap_jobs.ingest.job import main, table_properties
from ceap_jobs.ingest.sample import TimeRule
from ceap_jobs.ingest.union import IngestError, read_manifest, widen

T = "tpep_pickup_datetime timestamp_ntz"
TRIP_2011 = f"VendorID bigint, {T}, passenger_count bigint, fare_amount double"
TRIP_2023 = f"fare_amount double, VendorID int, {T}, passenger_count double, Airport_fee double"
TRIP_2024 = f"fare_amount double, VendorID int, {T}, passenger_count double, airport_fee double"


def write_trips(spark: SparkSession, path: Path, schema: str, row: tuple[Any, ...]) -> str:
    spark.createDataFrame([row], schema).coalesce(1).write.parquet(str(path))
    return str(path)


class Store:
    def __init__(self, files: dict[str, str]) -> None:
        self.files = files
        self.written: dict[str, str] = {}

    def get_object(self, **kw: Any) -> Any:
        body = self.files[f"s3://{kw['Bucket']}/{kw['Key']}"].encode()
        return {"Body": type("B", (), {"read": lambda _self: body})()}

    def put_object(self, **kw: Any) -> Any:
        self.written[f"s3://{kw['Bucket']}/{kw['Key']}"] = kw["Body"].decode()


@pytest.mark.parametrize(
    ("kinds", "want"),
    [
        (["int", "bigint"], "bigint"),
        (["smallint", "double"], "double"),
        (["float"], "double"),
        (["bigint", "string"], "string"),
        (["timestamp_ntz"], "timestamp_ntz"),
        (["timestamp", "timestamp_ntz"], "timestamp_ntz"),
        (["date", "bigint"], "string"),
    ],
)
def test_widen_picks_the_widest_common_type(kinds: list[str], want: str) -> None:
    assert widen(kinds) == want


def test_read_manifest_needs_files_and_one_format() -> None:
    def read(_uri: str) -> str:
        return '{"format": "parquet", "files": ["s3://l/a.parquet"]}'

    assert read_manifest(read, "s3://l/m").files == ["s3://l/a.parquet"]
    with pytest.raises(IngestError, match="no files"):
        read_manifest(lambda _uri: '{"format": "csv", "files": []}', "s3://l/m")
    with pytest.raises(IngestError, match="not csv or parquet"):
        read_manifest(lambda _uri: '{"format": "json", "files": ["x"]}', "s3://l/m")


def test_main_unions_tlc_schema_groups_by_name(spark: SparkSession, tmp_path: Path) -> None:
    t = datetime(2011, 1, 1, 8, 30)
    files = [
        write_trips(spark, tmp_path / "2011-01", TRIP_2011, (1, t, 2, 5.5)),
        write_trips(spark, tmp_path / "2023-01", TRIP_2023, (7.0, 2, t, 1.0, 1.25)),
        write_trips(spark, tmp_path / "2024-01", TRIP_2024, (8.0, 2, t, 3.0, 0.0)),
    ]
    store = Store({"s3://l/m.json": json.dumps({"format": "parquet", "files": files})})
    argv = ["--dataset_id", "trips", "--dataset_version", "1", "--manifest_uri", "s3://l/m.json"]
    argv += ["--catalog", "local", "--schemas_uri", "s3://a/ingest/trips/1/schemas.json"]
    argv += ["--distribution_mode", "hash"]
    assert main(argv, s3=store) == 3
    table = spark.table("local.ceap.ds_trips")
    types = dict(table.dtypes)
    assert types["tpep_pickup_datetime"] == "timestamp_ntz"
    assert types["passenger_count"] == "double"
    assert types["vendor_id"] == "bigint"
    fees = {r["fare_amount"]: r["airport_fee"] for r in table.collect()}
    assert fees == {5.5: None, 7.0: 1.25, 8.0: 0.0}
    assert table.where("_source_file LIKE '%2023-01/part-%'").count() == 1
    report = json.loads(store.written["s3://a/ingest/trips/1/schemas.json"])
    assert len(report["groups"]) == 3
    assert report["groups"][1]["columns"][-1] == "Airport_fee"
    assert report["rows"] == 3
    assert report["sampleRows"] == 3
    assert spark.table("local.ceap.ds_trips__sample").count() == 3


def test_main_reads_csv_groups_with_their_own_headers(spark: SparkSession, tmp_path: Path) -> None:
    a = tmp_path / "a.csv"
    a.write_text("Id,Amount\n1,2.5\n2,3\n", encoding="utf-8")
    b = tmp_path / "b.csv"
    b.write_text("Amount,Id,Note\n4,3,x\n", encoding="utf-8")
    store = Store({"s3://l/m.json": json.dumps({"format": "csv", "files": [str(a), str(b)]})})
    argv = ["--dataset_id", "mixed", "--dataset_version", "1", "--manifest_uri", "s3://l/m.json"]
    assert main([*argv, "--catalog", "local"], s3=store) == 3
    rows = spark.table("local.ceap.ds_mixed").orderBy("id").collect()
    assert [(r["id"], r["amount"], r["note"]) for r in rows] == [
        (1, 2.5, None),
        (2, 3.0, None),
        (3, 4.0, "x"),
    ]
    with pytest.raises(IngestError, match="needs --manifest_uri"):
        main(["--dataset_id", "nofiles", "--dataset_version", "1"])


def test_files_are_512_mb_and_a_year_or_month_table_writes_with_no_shuffle() -> None:
    year = table_properties(TimeRule("t", "year", ""), None)
    assert year["write.distribution-mode"] == "none"
    assert year["write.spark.fanout.enabled"] == "true"
    assert year["write.target-file-size-bytes"] == str(512 * 1024 * 1024)
    assert year["write.metadata.metrics.max-inferred-column-defaults"] == "1000"
    assert table_properties(TimeRule("t", "day", ""), None)["write.distribution-mode"] == "hash"
    assert table_properties(TimeRule("t", "day", ""), "none")["write.distribution-mode"] == "none"
