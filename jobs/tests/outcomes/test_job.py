from datetime import date, datetime, timedelta
from typing import Any

import pytest
from hypothesis import HealthCheck, given, settings
from hypothesis import strategies as st
from pyspark.sql import SparkSession

from ceap_jobs.outcomes.job import (
    OutcomeError,
    OutcomeProgram,
    measure_answered,
    measure_description,
    measure_outcomes,
    read_program,
    run,
    select_programs,
    write_outcomes,
)
from tests.outcomes.conftest import (
    ACTION_SCHEMA,
    CHOSEN,
    RUN,
    SNAPSHOT_SCHEMA,
    build_action,
    build_frames,
    build_gap,
    build_result,
    collect_by_gap,
)

AS_OF = date(2026, 12, 20)


def day(n: int) -> datetime:
    return CHOSEN + timedelta(days=n)


def test_answered_counts_answers_inside_the_window_for_both_arms(spark: SparkSession) -> None:
    gaps, actions, results = build_frames(
        spark,
        [build_gap(g) for g in ("a", "b", "c", "d")],
        [build_action("a"), build_action("b"), build_action("c", "holdout", "none", None)]
        + [build_action("d")],
        [build_result("a", day(3)), build_result("b", day(15))]
        + [build_result("c", day(2), source="replay")],
    )
    got = collect_by_gap(measure_answered(gaps, actions, results, AS_OF))
    assert {g: r["success"] for g, r in got.items()} == {
        "a": True,
        "b": False,
        "c": True,
        "d": False,
    }
    assert got["c"]["arm"] == "holdout" and got["c"]["replayed"] and not got["a"]["replayed"]
    assert got["a"]["window_end"] == date(2026, 12, 15) and got["a"]["final"]


def test_answered_is_not_final_before_the_window_ends(spark: SparkSession) -> None:
    gaps, actions, results = build_frames(
        spark, [build_gap("a")], [build_action("a")], [build_result("a", day(5))]
    )
    row = measure_answered(gaps, actions, results, date(2026, 12, 4)).collect()[0]
    assert not row["final"] and not row["success"]


def test_answered_ignores_dry_run_rows(spark: SparkSession) -> None:
    dry = (*build_action("a")[:6], True, *build_action("a")[7:])
    gaps, actions, results = build_frames(spark, [build_gap("a")], [dry], [])
    assert measure_answered(gaps, actions, results, AS_OF).count() == 0


def test_description_records_what_closed_the_gap(spark: SparkSession) -> None:
    gaps, actions, results = build_frames(
        spark,
        [build_gap(g) for g in ("f", "a", "o", "n", "late")],
        [build_action("f", kind="auto_fill"), build_action("a")]
        + [build_action(g, "holdout", "none", None) for g in ("o", "n", "late")],
        [build_result("f", day(0), kind="auto_fill"), build_result("f", day(1))]
        + [build_result("a", day(2))],
    )
    snapshot = spark.createDataFrame(
        [("s-o", date(2026, 12, 3)), ("s-n", date(2026, 12, 1)), ("s-late", date(2026, 12, 9))],
        SNAPSHOT_SCHEMA,
    )
    got = collect_by_gap(measure_description(gaps, actions, results, snapshot, AS_OF))
    closed = {g: (r["success"], r["closed_by"]) for g, r in got.items()}
    assert closed == {
        "f": (True, "fill"),
        "a": (True, "answer"),
        "o": (True, "organic"),
        "n": (False, None),
        "late": (False, None),
    }


def test_measure_outcomes_rejects_a_metric_without_a_measure(spark: SparkSession) -> None:
    with pytest.raises(OutcomeError, match="metric_not_supported"):
        measure_outcomes(spark, OutcomeProgram("p-1", "clicks"), AS_OF)


def test_write_outcomes_replaces_the_rows_of_the_same_run_and_gap(spark: SparkSession) -> None:
    table = "local.ceap.outcomes_merge"
    gaps, actions, results = build_frames(spark, [build_gap("a")], [build_action("a")], [])
    assert write_outcomes(spark, measure_answered(gaps, actions, results, AS_OF), table) == 1
    _, _, answered = build_frames(spark, [], [], [build_result("a", day(1))])
    write_outcomes(spark, measure_answered(gaps, actions, answered, AS_OF), table)
    rows = spark.table(table).collect()
    assert len(rows) == 1 and rows[0]["success"]


def test_write_outcomes_keeps_a_final_row_when_a_later_run_is_not_final(
    spark: SparkSession,
) -> None:
    table = "local.ceap.outcomes_keep_final"
    gaps, actions, results = build_frames(
        spark, [build_gap("a")], [build_action("a")], [build_result("a", day(1))]
    )
    write_outcomes(spark, measure_answered(gaps, actions, results, AS_OF), table)
    write_outcomes(spark, measure_answered(gaps, actions, results, date(2026, 12, 4)), table)
    rows = spark.table(table).collect()
    assert len(rows) == 1 and rows[0]["final"] and rows[0]["success"]


class FakeQuerier:
    def __init__(self, items: list[dict[str, Any]]) -> None:
        self.items = items
        self.calls: list[dict[str, Any]] = []

    def query(self, **kwargs: Any) -> Any:
        self.calls.append(kwargs)
        return {"Items": self.items}


def test_read_program_takes_the_latest_version() -> None:
    spec = "success: answered\ndataset: olist_orders\nsubject: order_id\n"
    db = FakeQuerier([{"specYaml": {"S": spec}}])
    got = read_program(db, "state", "review-request", "local")
    assert got == OutcomeProgram(
        "review-request", "answered", "olist_orders", "order_id", catalog="local"
    )
    assert db.calls[0]["ScanIndexForward"] is False
    with pytest.raises(OutcomeError, match="program_not_found"):
        read_program(FakeQuerier([]), "state", "x-1", "local")


def test_run_skips_a_metric_without_a_measure(
    spark: SparkSession, caplog: pytest.LogCaptureFixture
) -> None:
    db = FakeQuerier([{"specYaml": {"S": "success: clicks\n"}}])
    assert run(["--program", "fix-it", "--state_table", "state"], db) == 0
    assert "metric_not_supported" in caplog.text


gap_ids = st.lists(st.sampled_from("abcdefgh"), min_size=1, max_size=8)
answer_days = st.dictionaries(st.sampled_from("abcdefgh"), st.integers(0, 20), max_size=8)


@settings(
    max_examples=8, deadline=None, suppress_health_check=[HealthCheck.function_scoped_fixture]
)
@given(ids=gap_ids, answers=answer_days, runs=st.integers(1, 2))
def test_one_outcome_per_run_and_gap(
    spark: SparkSession, ids: list[str], answers: dict[str, int], runs: int
) -> None:
    run_ids = [RUN, RUN[:-1] + "F"][:runs]
    gaps = [build_gap(g, r) for r in run_ids for g in set(ids)]
    actions = [build_action(g, run_id=r) for r in run_ids for g in ids]
    results = [build_result(g, day(n)) for g, n in answers.items()]
    frames = build_frames(spark, gaps, actions, results)
    rows = measure_answered(*frames, AS_OF).collect()
    keys = [(r["run_id"], r["gap_id"]) for r in rows]
    assert len(keys) == len(set(keys)) == len(gaps)


@settings(
    max_examples=8, deadline=None, suppress_health_check=[HealthCheck.function_scoped_fixture]
)
@given(answers=answer_days, later=st.integers(1, 60))
def test_final_outcomes_do_not_change(
    spark: SparkSession, answers: dict[str, int], later: int
) -> None:
    ids = sorted(set(answers) | {"z"})
    frames = build_frames(
        spark,
        [build_gap(g) for g in ids],
        [build_action(g) for g in ids],
        [build_result(g, day(n)) for g, n in answers.items()],
    )
    first = collect_by_gap(measure_answered(*frames, AS_OF))
    second = collect_by_gap(measure_answered(*frames, AS_OF + timedelta(days=later)))
    for gap, row in first.items():
        assert not row["final"] or second[gap]["success"] == row["success"]


def test_select_programs_keeps_live_runs_of_the_last_30_days(spark: SparkSession) -> None:
    old = (
        *build_action("a")[:1],
        "old-one",
        *build_action("a")[2:7],
        datetime(2026, 10, 1),
        None,
        None,
    )
    dry = (*build_action("b")[:1], "dry-one", *build_action("b")[2:6], True, *build_action("b")[7:])
    frame = spark.createDataFrame([build_action("c"), old, dry], ACTION_SCHEMA)
    assert select_programs(frame, AS_OF) == ["review-request"]


def test_read_program_lists_the_joined_datasets() -> None:
    spec = "success: answered\ndataset: o\nsubject: order_id\n"
    spec += "joins:\n  customers: c\n  reviews: r\n"
    got = read_program(FakeQuerier([{"specYaml": {"S": spec}}]), "state", "reach", "local")
    assert got.joins == ("c", "r")
