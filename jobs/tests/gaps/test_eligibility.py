from datetime import date, datetime
from typing import Any

import pytest
from hypothesis import HealthCheck, given, settings
from hypothesis import strategies as hs
from pyspark.sql import DataFrame, SparkSession

from ceap_jobs.gaps.job import (
    RunMeta,
    apply_eligibility,
    attach_scores,
    find_gaps,
    render_gap_sql,
    snapshot_dataset,
    write_gaps,
)

RUN_DAY = date(2026, 12, 9)
RUN_ID = "01JF3Q8M6Y4K2T9W0B5N7C1D2E"
ACTION_SCHEMA = "subject string, dry_run boolean, status string, executed_at timestamp"


def build_gaps(spark: SparkSession) -> DataFrame:
    rows = [
        ("g1", "a", "f", None, False, False),
        ("g2", "b", "f", "d", True, True),
        ("g3", "c", "f", None, False, True),
        ("g4", "d", "f", None, False, False),
    ]
    return spark.createDataFrame(
        rows, "gap_id string, subject string, field string, detail string, x boolean, y boolean"
    )


def build_actions(spark: SparkSession) -> DataFrame:
    rows = [
        ("d", False, "executed", datetime(2026, 12, 1, 8)),
        ("a", False, "executed", datetime(2026, 10, 1, 8)),
        ("a", True, "executed", datetime(2026, 12, 8, 8)),
        ("a", False, "failed", datetime(2026, 12, 8, 8)),
        ("b", False, "executed", datetime(2026, 12, 9, 8)),
    ]
    return spark.createDataFrame(rows, ACTION_SCHEMA)


def collect_reasons(df: DataFrame) -> dict[str, tuple[bool, str | None]]:
    return {r["gap_id"]: (r["eligible"], r["excluded_reason"]) for r in df.collect()}


def test_exclude_flags_name_the_first_true_flag_in_spec_order(spark: SparkSession) -> None:
    got = collect_reasons(apply_eligibility(build_gaps(spark), ["x", "y"], 0, None, RUN_DAY))
    assert got == {
        "g1": (True, None),
        "g2": (False, "exclude:x"),
        "g3": (False, "exclude:y"),
        "g4": (True, None),
    }


@pytest.mark.parametrize(
    ("days", "want"),
    [
        (0, {"g1": (True, None), "g4": (True, None)}),
        (7, {"g1": (True, None), "g4": (True, None)}),
        (8, {"g1": (True, None), "g4": (False, "cooldown")}),
        (90, {"g1": (False, "cooldown"), "g4": (False, "cooldown")}),
    ],
)
def test_cooldown_counts_only_executed_live_actions(
    spark: SparkSession, days: int, want: dict[str, tuple[bool, str | None]]
) -> None:
    gaps = build_gaps(spark).where("gap_id IN ('g1', 'g4')")
    got = collect_reasons(apply_eligibility(gaps, ["x"], days, build_actions(spark), RUN_DAY))
    assert got == want


def test_exclude_wins_over_cooldown(spark: SparkSession) -> None:
    gaps = build_gaps(spark).where("gap_id = 'g2'")
    got = collect_reasons(apply_eligibility(gaps, ["x"], 30, build_actions(spark), RUN_DAY))
    assert got == {"g2": (False, "exclude:x")}


def test_write_gaps_replaces_the_rows_of_the_same_run(spark: SparkSession) -> None:
    table = "local.ceap.gaps_write"
    meta = RunMeta(RUN_ID, "catalog-fill", 3, RUN_DAY)
    marked = attach_scores(apply_eligibility(build_gaps(spark), ["x", "y"], 0, None, RUN_DAY), None)
    first = write_gaps(marked, table, meta)
    again = write_gaps(marked.where("gap_id != 'g4'"), table, meta)
    other = write_gaps(marked, table, RunMeta("01JF3Q8M6Y4K2T9W0B5N7C1D2F", "p-x", 1, RUN_DAY))
    assert (first.gaps, first.subjects, first.eligible_gaps, first.eligible_subjects) == (
        4,
        4,
        2,
        2,
    )
    assert (again.gaps, again.eligible_gaps) == (3, 1)
    assert other.gaps == 4
    row = spark.table(table).where(f"run_id = '{RUN_ID}' AND gap_id = 'g2'").first()
    assert row is not None
    assert (row["program"], row["program_version"], row["run_day"]) == ("catalog-fill", 3, RUN_DAY)
    assert (row["eligible"], row["excluded_reason"]) == (False, "exclude:x")


def test_write_gaps_refuses_a_run_id_that_is_not_a_ulid(spark: SparkSession) -> None:
    marked = attach_scores(apply_eligibility(build_gaps(spark), [], 0, None, RUN_DAY), None)
    with pytest.raises(ValueError, match="ULID"):
        write_gaps(marked, "local.ceap.gaps_write", RunMeta("x' OR '1'='1", "p-x", 1, RUN_DAY))


ROW = hs.tuples(
    hs.sampled_from(["A1", "A2", "B7", "C3", "ü9"]),
    hs.booleans(),
    hs.integers(min_value=0, max_value=800),
)
GAP_SQL = (
    "SELECT code AS subject, 'description' AS field, min(note) AS detail, "
    "max(sold) < date '{{run_day}}' - INTERVAL '365' DAY AS old "
    "FROM {{dataset}} WHERE blank GROUP BY code"
)


def build_dataset(spark: SparkSession, rows: list[Any], table: str) -> None:
    base = date(2025, 1, 1).toordinal()
    data = [
        (code, blank, f"n{n % 3}", date.fromordinal(base + day), 1, date(2024, 1, 1))
        for n, (code, blank, day) in enumerate(rows)
    ]
    data.append(("ZZ", True, "n0", date(2025, 1, 1), 2, date(2024, 1, 1)))
    schema = "code string, blank boolean, note string, sold date"
    schema += ", _dataset_version int, _ingest_day date"
    spark.createDataFrame(data, schema).writeTo(table).using("iceberg").createOrReplace()


def find_reasons(spark: SparkSession, table: str, run_day: date) -> set[tuple[Any, ...]]:
    view = snapshot_dataset(spark, table, 1, run_day)
    gaps = find_gaps(spark, render_gap_sql(GAP_SQL, view, run_day), "p-x", ["old"])
    marked = apply_eligibility(gaps.repartition(3), ["old"], 0, None, run_day)
    return {(r["gap_id"], r["eligible"], r["excluded_reason"]) for r in marked.collect()}


@settings(
    max_examples=12, deadline=None, suppress_health_check=[HealthCheck.function_scoped_fixture]
)
@given(rows=hs.lists(ROW, min_size=1, max_size=30), offset=hs.integers(0, 900))
def test_the_same_day_gives_the_same_gaps(
    spark: SparkSession, rows: list[Any], offset: int
) -> None:
    table = "local.ceap.ds_property"
    build_dataset(spark, rows, table)
    run_day = date.fromordinal(date(2025, 1, 1).toordinal() + offset)
    first = find_reasons(spark, table, run_day)
    build_dataset(spark, list(reversed(rows)), table)
    assert find_reasons(spark, table, run_day) == first
    assert len({gap_id for gap_id, _, _ in first}) == len(first)
    assert len(first) == len({code for code, blank, _ in rows if blank})


def test_attach_scores_takes_the_newest_score_per_subject(spark: SparkSession) -> None:
    marked = apply_eligibility(build_gaps(spark), [], 0, None, RUN_DAY)
    subject = marked.first()["subject"]  # type: ignore[index]
    scores = spark.createDataFrame(
        [(subject, 0.2, 1, datetime(2026, 1, 1)), (subject, 0.7, 2, datetime(2026, 1, 2))],
        "subject string, score double, model_version int, scored_at timestamp",
    )
    rows = {r["subject"]: r for r in attach_scores(marked, scores).collect()}
    assert (rows[subject]["score"], rows[subject]["model_version"]) == (0.7, 2)
    assert sum(r["score"] is None for r in rows.values()) == len(rows) - 1


def test_attach_scores_without_a_scores_table_leaves_them_empty(spark: SparkSession) -> None:
    marked = apply_eligibility(build_gaps(spark), [], 0, None, RUN_DAY)
    rows = attach_scores(marked, None).collect()
    assert all(r["score"] is None and r["model_version"] is None for r in rows)
