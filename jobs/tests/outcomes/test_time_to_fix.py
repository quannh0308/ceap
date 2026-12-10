from datetime import date, datetime, timedelta

from pyspark.sql import SparkSession

from ceap_jobs.outcomes.job import measure_time_to_fix
from tests.outcomes.conftest import (
    ACTION_SCHEMA,
    CHOSEN,
    GAP_SCHEMA,
    RUN,
    RUN_DAY,
    build_action,
    collect_by_gap,
)

AS_OF = date(2026, 12, 20)
RESULTS = (
    "program string, gap_id string, kind string, source string, captured_at timestamp, "
    "action_id string, value string"
)
LATER_RUN = "01JF3Q8M6Y4K2T9W0B5N7C1D2F"


def gap_row(gap_id: str, run_id: str = RUN, run_day: date = RUN_DAY) -> tuple[object, ...]:
    return (run_id, "data-fix", 1, run_day, gap_id, f"s-{gap_id}")


def test_time_to_fix_records_who_closed_each_gap(spark: SparkSession) -> None:
    later = RUN_DAY + timedelta(days=2)
    gaps = spark.createDataFrame(
        [gap_row(g) for g in "frho"]
        + [gap_row("o", LATER_RUN, later), gap_row("x", LATER_RUN, later)],
        GAP_SCHEMA,
    )
    actions = spark.createDataFrame(
        [
            build_action("f", kind="fix"),
            build_action("r", kind="route"),
            build_action("h", arm="holdout", kind="none", executed=None),
            build_action("o", kind="route"),
        ],
        ACTION_SCHEMA,
    )
    fixed = CHOSEN + timedelta(hours=5)
    results = spark.createDataFrame(
        [
            ("data-fix", "f", "job_state", "glue", fixed, "a-f", "SUCCEEDED"),
            ("data-fix", "r", "job_state", "glue", fixed, "a-r", "FAILED"),
        ],
        RESULTS,
    )
    got = collect_by_gap(measure_time_to_fix(gaps, actions, results, AS_OF))
    assert got["f"]["closed_by"] == "fix" and got["f"]["time_to_fix_hours"] == 5.0
    assert got["r"]["closed_by"] == "route"
    assert got["r"]["time_to_fix_hours"] == (datetime(2026, 12, 3) - CHOSEN).total_seconds() / 3600
    assert got["h"]["closed_by"] == "none" and got["h"]["time_to_fix_hours"] == 48.0
    assert got["o"]["success"] is False and got["o"]["closed_by"] is None
    assert got["o"]["time_to_fix_hours"] is None
