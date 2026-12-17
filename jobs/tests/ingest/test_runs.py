from datetime import date

from pyspark.sql import DataFrame, SparkSession
from pyspark.sql import functions as sf

from ceap_jobs.ingest.job import add_ingest_columns, parse_args, write_dataset, write_sample
from ceap_jobs.ingest.runs import distinct_from_sketches, thin_samples, thin_shares, write_sketches
from ceap_jobs.profile.job import profile_version

DAY = date(2026, 12, 17)


def run_rows(spark: SparkSession, start: int, n: int, run: int) -> DataFrame:
    df = spark.range(start, start + n).select(
        sf.col("id").alias("k"), (sf.col("id") % 7).alias("g")
    )
    return add_ingest_columns(df, 1, DAY, run=run)


def test_append_ingest_deletes_only_its_run_and_a_rerun_keeps_the_count(
    spark: SparkSession,
) -> None:
    table = "local.ceap.ds_append"
    assert write_dataset(run_rows(spark, 0, 10, 1), table, 1, run=1) == 10
    assert write_dataset(run_rows(spark, 10, 5, 2), table, 1, run=2) == 5
    assert write_dataset(run_rows(spark, 10, 5, 2), table, 1, run=2) == 5
    rows = spark.table(table).groupBy("_run").count().orderBy("_run").collect()
    assert [(r["_run"], r["count"]) for r in rows] == [(1, 10), (2, 5)]
    spec = spark.sql(f"SELECT * FROM {table}.partitions").columns
    assert "partition" in spec


def test_per_run_sketches_give_the_distinct_count_of_one_pass(spark: SparkSession) -> None:
    table = "local.ceap.ds_sketch"
    a, b = run_rows(spark, 0, 3000, 1), run_rows(spark, 2000, 3000, 2)
    write_sketches(a, table, 1)
    write_sketches(b, table, 2)
    write_sketches(b, table, 2)
    one_pass = a.unionByName(b).agg(sf.count_distinct("k")).first()
    got = distinct_from_sketches(spark, table)
    assert one_pass is not None
    assert abs(got["k"] - one_pass[0]) / one_pass[0] < 0.03
    assert got["g"] == 7


def test_thin_shares_keep_each_run_in_proportion_to_its_rows() -> None:
    assert thin_shares({1: 50, 2: 50}, {1: 1000, 2: 1000}, 200) == {}
    shares = thin_shares({1: 100, 2: 100}, {1: 3000, 2: 1000}, 100)
    assert shares == {1: 0.75, 2: 0.25}


def test_thin_step_lowers_older_runs_and_is_the_same_for_the_same_runs(spark: SparkSession) -> None:
    table = "local.ceap.ds_thin"
    for run, (start, n) in enumerate([(0, 400), (400, 400)], start=1):
        rows = run_rows(spark, start, n, run)
        write_dataset(rows, table, 1, run=run)
        write_sample(rows.withColumn("_sample_weight", sf.lit(1.0)), table + "__sample", 1, run)
    shares = thin_samples(spark, table + "__sample", 1, cap=400)
    assert shares == {1: 0.5, 2: 0.5}
    first = sorted(r["k"] for r in spark.table(table + "__sample").collect())
    weights = {r["_sample_weight"] for r in spark.table(table + "__sample").collect()}
    assert 300 < len(first) < 500
    assert weights == {2.0}


def test_parse_args_reads_run_and_skip_detect() -> None:
    args = parse_args(
        [
            "--dataset_id",
            "logs_a",
            "--dataset_version",
            "1",
            "--run",
            "3",
            "--skip_detect",
            "param_1,param_types",
        ]
    )
    assert (args.run, args.skip_detect) == (3, ["param_1", "param_types"])
    plain = parse_args(["--dataset_id", "logs_a", "--dataset_version", "1"])
    assert (plain.run, plain.skip_detect) == (None, [])


def test_the_profile_reads_distinct_counts_from_the_run_sketches(spark: SparkSession) -> None:
    table = "local.ceap.ds_sketched"
    for run, start in ((1, 0), (2, 2000)):
        rows = run_rows(spark, start, 3000, run)
        write_dataset(rows, table, 1, run=run)
        write_sketches(rows, table, run)
    spark.sql(f"UPDATE {table}__sketch SET sketch = NULL WHERE column_name = 'g'")
    profiles = {p.column_name: p for p in profile_version(spark, table, 1)[0]}
    assert abs(profiles["k"].distinct_count - 5000) / 5000 < 0.03
    assert profiles["g"].distinct_count == 0 and profiles["k"].row_count == 6000
