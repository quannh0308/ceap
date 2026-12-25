import json
from collections.abc import Sequence
from datetime import datetime, timedelta
from pathlib import Path

from pyspark.sql import SparkSession

from ceap_jobs.profile.kinds import (
    Profiled,
    find_event_time,
    find_kinds,
    object_kind,
    record,
)

WORDS = [
    "the",
    "parcel",
    "arrived",
    "late",
    "and",
    "the",
    "box",
    "was",
    "crushed",
    "on",
    "one",
    "side",
    "again",
]


def notes(n: int) -> list[str]:
    return [" ".join(WORDS[i % 5 :] + [str(i)]) for i in range(n)]


def profiled(
    spark: SparkSession, rows: Sequence[tuple[object, ...]], schema: str
) -> list[Profiled]:
    df = spark.createDataFrame(rows, schema)
    out = []
    for name, kind in df.dtypes:
        nn = df.where(f"`{name}` IS NOT NULL").count()
        distinct = df.select(name).distinct().where(f"`{name}` IS NOT NULL").count()
        out.append(Profiled(name, kind, nn, distinct, None))
    return out


def test_text_column_is_text_and_short_codes_stay_tabular(spark: SparkSession) -> None:
    rows = [(t, f"C{i % 7}", i) for i, t in enumerate(notes(300))]
    schema = "note string, code string, n bigint"
    df = spark.createDataFrame(rows, schema)
    got = {k.column: k for k in find_kinds(df, profiled(spark, rows, schema), None, {}, {})}
    assert got["note"].input_kind == "text"
    assert got["note"].why.startswith("free text: median length")
    assert got["code"].input_kind == "tabular"
    assert "short values" in got["code"].why
    assert (got["n"].input_kind, got["n"].why) == ("tabular", "a bigint column")


def test_under_100_values_stay_tabular_and_role_wins(spark: SparkSession) -> None:
    rows = [(t, t) for t in notes(60)]
    schema = "a string, b string"
    df = spark.createDataFrame(rows, schema)
    got = {
        k.column: k for k in find_kinds(df, profiled(spark, rows, schema), None, {}, {"b": "text"})
    }
    assert got["a"].input_kind == "tabular"
    assert got["a"].why == "60 non-empty values, under 100, too few to tell text"
    assert got["b"].input_kind == "text"


def test_uri_column_without_read_rights_says_why(spark: SparkSession) -> None:
    rows = [(f"s3://some-bucket/k/{i}.bin",) for i in range(150)]
    df = spark.createDataFrame(rows, "u string")
    (got,) = find_kinds(df, profiled(spark, rows, "u string"), None, {}, {})
    assert got.input_kind == "tabular"
    assert "150 unreadable" in got.why


def test_object_kind_takes_the_majority_and_names_the_mix() -> None:
    from collections import Counter

    p = Profiled("o", "string", 60, 60, None)
    got = object_kind(p, Counter(image=50, video=10), [], "magic bytes")
    assert (got.input_kind, got.probed) == ("image", 60)
    assert got.why == "magic bytes of 60 objects: 50 image, 10 video"
    assert object_kind(p, Counter(image=20, unknown=40), [], "magic bytes").input_kind == "tabular"


def days(n: int) -> str:
    start = datetime(2026, 1, 1)
    return json.dumps([{"day": str((start + timedelta(d)).date()), "count": 1} for d in range(n)])


def test_event_time_needs_20_days_and_skips_file_columns() -> None:
    dated = [Profiled("at", "timestamp", 99, 99, days(30)), Profiled("x", "date", 9, 9, days(5))]
    assert find_event_time(dated, set())[0] == "at"
    assert find_event_time(dated, {"at"}) == (
        None,
        "the best time column x has 5 distinct days among all rows, "
        "as no label is set yet, under 20",
    )
    assert find_event_time([Profiled("m", "timestamp", 1, 1, days(40))], {"m"})[0] is None
    assert find_event_time([], set()) == (None, "no time column")
    assert find_event_time(dated, set(), {"at": 12, "x": 25})[0] == "x"
    assert find_event_time(dated, set(), {"at": 12})[1] == (
        "the best time column at has 12 distinct days among labelled rows, under 20"
    )


def test_record_writes_the_table_with_event_time(spark: SparkSession) -> None:
    start = datetime(2026, 1, 1)
    rows = [(start + timedelta(days=i % 40), f"v{i}") for i in range(200)]
    df = spark.createDataFrame(rows, "at timestamp, v string")
    df.writeTo("local.ceap.ds_kindsrec").using("iceberg").create()
    found = [
        Profiled("at", "timestamp", 200, 40, days(40)),
        Profiled("v", "string", 200, 200, None),
    ]
    doc = record(spark, df, "local.ceap.ds_kindsrec", found, 3, [], None)
    assert doc["eventTime"] == "at"
    table = spark.table("local.ceap.ds_kindsrec__kinds").where("data_version = 3")
    assert table.where("event_time AND column_name = 'at'").count() == 1


def test_settings_load_from_a_zipped_library(tmp_path: Path) -> None:
    import subprocess
    import sys
    import zipfile

    src = Path(__file__).resolve().parents[2] / "src"
    lib = tmp_path / "lib.zip"
    with zipfile.ZipFile(lib, "w") as z:
        for f in (src / "ceap_jobs").rglob("*"):
            if f.suffix in (".py", ".json"):
                z.write(f, f.relative_to(src))
    code = "from ceap_jobs.profile import kinds; print(kinds.load_settings()['minValues'])"
    out = subprocess.run(
        [sys.executable, "-c", code],
        env={"PYTHONPATH": str(lib)},
        capture_output=True,
        text=True,
        check=True,
    )
    assert out.stdout.strip() == "100"


def test_with_a_label_only_labelled_rows_count(spark: SparkSession) -> None:
    start = datetime(2026, 1, 1)
    rows = [(start + timedelta(days=i), "yes" if i < 10 else None) for i in range(40)]
    df = spark.createDataFrame(rows, "at timestamp, outcome string")
    df.writeTo("local.ceap.ds_kindslab").using("iceberg").create()
    found = [
        Profiled("at", "timestamp", 40, 40, days(40)),
        Profiled("outcome", "string", 10, 1, None),
    ]
    plain = record(spark, df, "local.ceap.ds_kindslab", found, 1, [], None)
    assert plain["eventTime"] == "at"
    labelled = record(
        spark, df, "local.ceap.ds_kindslab", found, 2, ["--label_column", "outcome"], None
    )
    assert labelled["eventTime"] is None
    why = (
        spark.table("local.ceap.ds_kindslab__kinds")
        .where("data_version = 2 AND column_name = ''")
        .first()
    )
    assert why is not None
    assert (
        why["why"] == "the best time column at has 10 distinct days among labelled rows, under 20"
    )


def test_a_label_column_not_in_the_table_is_named(spark: SparkSession) -> None:
    start = datetime(2026, 1, 1)
    rows = [(start + timedelta(days=i),) for i in range(30)]
    df = spark.createDataFrame(rows, "at timestamp")
    df.writeTo("local.ceap.ds_kindsgone").using("iceberg").create()
    found = [Profiled("at", "timestamp", 30, 30, days(30))]
    doc = record(
        spark, df, "local.ceap.ds_kindsgone", found, 1, ["--label_column", "nothere"], None
    )
    assert doc["eventTime"] == "at"
    row = spark.table("local.ceap.ds_kindsgone__kinds").where("column_name = ''").first()
    assert row is not None
    assert "all rows, as the label column nothere is not in the table" in row["why"]
