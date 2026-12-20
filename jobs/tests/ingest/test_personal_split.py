import json
from pathlib import Path
from typing import Any

import pytest
from pyspark.sql import SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.data.bank import write_bank
from ceap_jobs.ingest.job import IngestError, main
from ceap_jobs.personal.detect import Finding
from ceap_jobs.personal.hash import hash_value
from ceap_jobs.personal.split import build_findings, hash_column, write_findings

FIXTURES = Path(__file__).parents[3] / "fixtures"
KEY = "test-key"


class FakeSecrets:
    def __init__(self) -> None:
        self.asked: list[str] = []

    def get_secret_value(self, **kwargs: Any) -> dict[str, str]:
        self.asked.append(kwargs["SecretId"])
        return {"SecretString": KEY}


def run_ingest(source: str, dataset: str, secrets: FakeSecrets | None) -> int:
    argv = ["--dataset_id", dataset, "--dataset_version", "1", "--source_uri", source]
    argv += ["--format", "csv", "--catalog", "local", "--personal_catalog", "localpersonal"]
    return main([*argv, "--personal_key_name", "ceap/test/personal-key"], secrets)


@pytest.fixture(scope="module")
def clients(tmp_path_factory: pytest.TempPathFactory) -> Path:
    return write_bank(tmp_path_factory.mktemp("bank"))[0]


def test_raw_personal_columns_leave_the_shared_table(spark: SparkSession, clients: Path) -> None:
    secrets = FakeSecrets()
    assert run_ingest(str(clients), "bank_clients", secrets) == 2000
    assert secrets.asked == ["ceap/test/personal-key"]
    shared = spark.table("local.ceap.ds_bank_clients")
    personal = ["ho_ten", "so_dien_thoai", "cccd", "birth_number", "dia_chi"]
    assert not set(personal) & set(shared.columns)
    assert {f"{c}__h" for c in personal} <= set(shared.columns)
    assert "branch" in shared.columns
    raw = spark.read.csv(str(clients), header=True).first()
    assert raw is not None
    first = shared.where(f"client_id = '{raw['client_id']}'").first()
    assert first is not None
    assert first["so_dien_thoai__h"] == hash_value(KEY.encode(), "phone", raw["so_dien_thoai"])


def test_raw_values_go_to_the_personal_table_once(spark: SparkSession, clients: Path) -> None:
    values = spark.table("localpersonal.ceap.ds_bank_clients")
    phones = values.where("column_name = 'so_dien_thoai'")
    assert phones.count() == phones.select("value").distinct().count()
    assert {r["normaliser"] for r in phones.collect()} == {"phone@1"}
    findings = spark.table("local.ceap.personal_columns").where("dataset_id = 'bank_clients'")
    kinds = {r["column_name"]: r["kind"] for r in findings.collect()}
    assert kinds["cccd"] == "citizen_id"
    assert len(kinds) == 5


def test_a_dataset_with_no_personal_column_keeps_its_columns(spark: SparkSession) -> None:
    secrets = FakeSecrets()
    assert run_ingest(str(FIXTURES / "paysim.csv"), "paysim_split", secrets) == 5000
    assert secrets.asked == []
    assert "name_orig" in spark.table("local.ceap.ds_paysim_split").columns
    found = spark.table("local.ceap.personal_columns").where("dataset_id = 'paysim_split'")
    assert found.count() == 0


def test_a_key_name_without_a_client_fails(clients: Path) -> None:
    with pytest.raises(IngestError, match="no Secrets Manager client"):
        run_ingest(str(clients), "bank_clients_nokey", None)


def test_spark_hashes_equal_python_hashes(spark: SparkSession) -> None:
    cases = json.loads(
        (Path(__file__).parents[3] / "packs" / "testdata" / "personal-cases.json").read_text()
    )
    pairs = [(c["kind"], c["in"]) for c in cases["normalise"] + cases["hash"]]
    pairs += [("name", "  Ánh   ĐẶNG  "), ("email", " X@Y.io ")]
    df = spark.createDataFrame(pairs, ["kind", "value"])
    for kind, value in pairs:
        row = (
            df.where((sf.col("kind") == kind) & (sf.col("value") == value))
            .select(hash_column(KEY.encode(), kind, sf.col("value")).alias("h"))
            .first()
        )
        assert row is not None
        assert row["h"] == hash_value(KEY.encode(), kind, value), (kind, value)


def test_findings_write_no_empty_partition(spark: SparkSession) -> None:
    row = ("ds", 1, "phone", "phone", "values look like phones", "phone@1")
    assert build_findings(spark, [row, row]).rdd.getNumPartitions() == 1
    assert build_findings(spark, []).rdd.getNumPartitions() == 0


def test_no_findings_append_nothing(spark: SparkSession) -> None:
    table = "local.ceap.personal_columns_empty"
    df = spark.createDataFrame([("x",)], ["plain"])
    found = [Finding("phone", "phone", "values look like phones", "phone@1")]
    write_findings(df, found, "ds_a", 1, table)
    appends = f"SELECT count(*) AS n FROM {table}.snapshots WHERE operation = 'append'"
    before = spark.sql(appends).first()
    write_findings(df, [], "ds_b", 1, table)
    after = spark.sql(appends).first()
    assert before is not None and after is not None
    assert after["n"] == before["n"]
    assert spark.table(table).count() == 1


def test_a_fresh_store_creates_the_findings_table_without_touching_a_data_file(
    spark: SparkSession,
) -> None:
    name = "personal_columns_cold"
    table = f"local.ceap.{name}"
    assert not spark.catalog.tableExists(table)
    data = Path(str(spark.conf.get("spark.sql.catalog.local.warehouse"))) / "ceap" / name / "data"
    data.mkdir(parents=True)
    data.chmod(0o555)
    try:
        df = spark.createDataFrame([("x",)], ["plain"])
        write_findings(df, [], "ds_cold", 1, table)
    finally:
        data.chmod(0o755)
    assert spark.table(table).count() == 0
    fields = spark.sql(f"SELECT * FROM {table}.partitions").columns
    assert "partition" in fields
    found = [Finding("phone", "phone", "values look like phones", "phone@1")]
    write_findings(df, found, "ds_cold", 2, table)
    assert spark.table(table).count() == 1
